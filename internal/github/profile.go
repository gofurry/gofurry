package github

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

const preflightQuery = `query CredentialCheck { rateLimit { remaining } }`

const repositorySelection = `
	totalCount
	pageInfo { hasNextPage endCursor }
	nodes { id visibility isFork owner { login } stargazerCount }
`

const profileQuery = `query Profile($login: String!, $from: DateTime!, $to: DateTime!) {
	user(login: $login) {
		login
		pullRequests(first: 1) { totalCount }
		issues(first: 1) { totalCount }
		contributionsCollection(from: $from, to: $to) {
			totalCommitContributions
			totalRepositoriesWithContributedCommits
			totalPullRequestReviewContributions
			contributionCalendar {
				totalContributions
				weeks { contributionDays { date contributionCount } }
			}
		}
		repositories(first: 100, ownerAffiliations: [OWNER], visibility: PUBLIC, isFork: false, orderBy: {field: CREATED_AT, direction: ASC}) {
			` + repositorySelection + `
		}
	}
}`

const repositoriesQuery = `query Repositories($login: String!, $after: String!) {
	user(login: $login) {
		login
		repositories(first: 100, after: $after, ownerAffiliations: [OWNER], visibility: PUBLIC, isFork: false, orderBy: {field: CREATED_AT, direction: ASC}) {
			` + repositorySelection + `
		}
	}
}`

type repository struct {
	ID             string
	Visibility     string
	IsFork         *bool
	Owner          *struct{ Login string }
	StargazerCount *int64
}

type repositories struct {
	Nodes      []*repository
	TotalCount *int64
	PageInfo   *struct {
		HasNextPage *bool
		EndCursor   string
	}
}

type count struct{ TotalCount *int64 }

type profileResponse struct {
	User *struct {
		Login                   string
		PullRequests            count
		Issues                  count
		Repositories            *repositories
		ContributionsCollection struct {
			TotalCommitContributions                *int64
			TotalRepositoriesWithContributedCommits *int64
			TotalPullRequestReviewContributions     *int64
			ContributionCalendar                    struct {
				TotalContributions *int64
				Weeks              []struct {
					ContributionDays []struct {
						Date              string
						ContributionCount *int64
					}
				}
			}
		}
	}
}

// Fetch reads only aggregate activity and public repository metadata.
func (c *Client) Fetch(ctx context.Context, username string, window stats.Window) (stats.Input, error) {
	if c.token == "" {
		return stats.Input{}, errors.New("GITHUB_TOKEN is required for GitHub GraphQL")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	// Check OAuth scopes before making queries that could return restricted aggregates.
	var credential struct {
		RateLimit *struct{ Remaining *int }
	}
	if err := c.query(ctx, preflightQuery, nil, &credential); err != nil {
		return stats.Input{}, fmt.Errorf("check GitHub credential: %w", err)
	}
	if credential.RateLimit == nil || credential.RateLimit.Remaining == nil {
		return stats.Input{}, errors.New("GitHub GraphQL credential check is missing rate limit information")
	}
	if *credential.RateLimit.Remaining <= 0 {
		return stats.Input{}, errors.New("GitHub GraphQL rate limit exhausted")
	}

	var data profileResponse
	if err := c.query(ctx, profileQuery, map[string]string{
		"login": username,
		"from":  window.Start.UTC().Format(time.RFC3339Nano),
		"to":    window.End.UTC().AddDate(0, 0, 1).Add(-time.Nanosecond).Format(time.RFC3339Nano),
	}, &data); err != nil {
		return stats.Input{}, fmt.Errorf("fetch GitHub profile: %w", err)
	}
	user := data.User
	if user == nil || !strings.EqualFold(user.Login, username) {
		return stats.Input{}, errors.New("GitHub GraphQL did not return the requested user")
	}
	stars, err := c.fetchStars(ctx, username, user.Repositories)
	if err != nil {
		return stats.Input{}, err
	}
	contributions := user.ContributionsCollection
	calendar := contributions.ContributionCalendar
	input := stats.Input{
		Stars:         stars,
		PullRequests:  user.PullRequests.TotalCount,
		Issues:        user.Issues.TotalCount,
		Commits:       contributions.TotalCommitContributions,
		Repositories:  contributions.TotalRepositoriesWithContributedCommits,
		CodeReviews:   contributions.TotalPullRequestReviewContributions,
		CalendarTotal: calendar.TotalContributions,
	}
	for _, week := range calendar.Weeks {
		for _, day := range week.ContributionDays {
			input.Days = append(input.Days, stats.Day{Date: day.Date, Count: day.ContributionCount})
		}
	}
	return input, nil
}

// fetchStars verifies traversal integrity before accepting a total. A missing node
// or scalar makes Stars unavailable, even when there are other known contributions.
func (c *Client) fetchStars(ctx context.Context, username string, page *repositories) (*int64, error) {
	if page == nil {
		return nil, nil
	}
	total := page.TotalCount
	var received, stars int64
	complete := true
	repoIDs := make(map[string]bool)
	cursors := make(map[string]bool)
	for {
		if page == nil || page.Nodes == nil || page.PageInfo == nil || page.PageInfo.HasNextPage == nil {
			return nil, errors.New("GitHub GraphQL repository page is incomplete")
		}
		if total == nil || page.TotalCount == nil || *page.TotalCount != *total || *total < 0 {
			return nil, errors.New("GitHub GraphQL repository count changed or is missing")
		}
		received += int64(len(page.Nodes))
		for _, repo := range page.Nodes {
			if repo == nil || repo.ID == "" {
				complete = false
				continue
			}
			if repoIDs[repo.ID] {
				return nil, errors.New("GitHub GraphQL repeatedly returned a repository")
			}
			repoIDs[repo.ID] = true
			// Keep the ownership and public/non-fork filters even if the API
			// returns a node outside the requested set.
			if (repo.Visibility != "" && repo.Visibility != "PUBLIC") ||
				(repo.IsFork != nil && *repo.IsFork) ||
				(repo.Owner != nil && repo.Owner.Login != "" && !strings.EqualFold(repo.Owner.Login, username)) {
				continue
			}
			if repo.Visibility == "" || repo.IsFork == nil || repo.Owner == nil || repo.Owner.Login == "" ||
				repo.StargazerCount == nil || *repo.StargazerCount < 0 {
				complete = false
				continue
			}
			if *repo.StargazerCount > math.MaxInt64-stars {
				return nil, errors.New("GitHub GraphQL star total exceeds the supported range")
			}
			stars += *repo.StargazerCount
		}
		if received > *total {
			return nil, errors.New("GitHub GraphQL returned more repositories than expected")
		}
		if !*page.PageInfo.HasNextPage {
			break
		}
		cursor := page.PageInfo.EndCursor
		if cursor == "" || cursors[cursor] || received == *total || len(page.Nodes) == 0 {
			return nil, errors.New("GitHub GraphQL repository pagination did not advance")
		}
		cursors[cursor] = true
		var data profileResponse
		if err := c.query(ctx, repositoriesQuery, map[string]string{"login": username, "after": cursor}, &data); err != nil {
			return nil, fmt.Errorf("fetch GitHub repository page: %w", err)
		}
		if data.User == nil || !strings.EqualFold(data.User.Login, username) {
			return nil, errors.New("GitHub GraphQL repository page is missing the requested user")
		}
		page = data.User.Repositories
	}
	if received != *total {
		return nil, errors.New("GitHub GraphQL returned fewer repositories than expected")
	}
	if !complete {
		return nil, nil
	}
	return &stars, nil
}
