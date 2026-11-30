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
	nodes { id visibility isFork owner { login } stargazerCount forkCount }
`

const profileQuery = `query Profile($login: String!, $from: DateTime!, $to: DateTime!) {
	user(login: $login) {
		login
		pullRequests(first: 1) { totalCount }
		issues(first: 1) { totalCount }
		followers(first: 1) { totalCount }
		contributionsCollection(from: $from, to: $to) {
			totalCommitContributions
			totalRepositoriesWithContributedCommits
			totalPullRequestReviewContributions
			totalPullRequestContributions
			totalIssueContributions
			totalRepositoryContributions
			restrictedContributionsCount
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
	ForkCount      *int64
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
		Followers               count
		Repositories            *repositories
		ContributionsCollection struct {
			TotalCommitContributions                *int64
			TotalRepositoriesWithContributedCommits *int64
			TotalPullRequestReviewContributions     *int64
			TotalPullRequestContributions           *int64
			TotalIssueContributions                 *int64
			TotalRepositoryContributions            *int64
			RestrictedContributionsCount            *int64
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
	repos, err := c.fetchRepositoryTotals(ctx, username, user.Repositories)
	if err != nil {
		return stats.Input{}, err
	}
	contributions := user.ContributionsCollection
	calendar := contributions.ContributionCalendar
	input := stats.Input{
		Stars:                   repos.stars,
		PullRequests:            user.PullRequests.TotalCount,
		Issues:                  user.Issues.TotalCount,
		Forks:                   repos.forks,
		Followers:               user.Followers.TotalCount,
		PublicRepos:             repos.publicRepos,
		Commits:                 contributions.TotalCommitContributions,
		Repositories:            contributions.TotalRepositoriesWithContributedCommits,
		CodeReviews:             contributions.TotalPullRequestReviewContributions,
		ContributedPullRequests: contributions.TotalPullRequestContributions,
		OpenedIssues:            contributions.TotalIssueContributions,
		CreatedRepos:            contributions.TotalRepositoryContributions,
		CalendarTotal:           calendar.TotalContributions,
		RestrictedContributions: contributions.RestrictedContributionsCount,
	}
	for _, week := range calendar.Weeks {
		for _, day := range week.ContributionDays {
			input.Days = append(input.Days, stats.Day{Date: day.Date, Count: day.ContributionCount})
		}
	}
	return input, nil
}

type repositoryTotals struct {
	stars       *int64
	forks       *int64
	publicRepos *int64
}

// fetchRepositoryTotals verifies traversal integrity and only returns totals
// for metrics with complete inputs.
func (c *Client) fetchRepositoryTotals(ctx context.Context, username string, page *repositories) (repositoryTotals, error) {
	if page == nil {
		return repositoryTotals{}, nil
	}
	total := page.TotalCount
	var received, stars, forks, publicRepos int64
	complete := true
	starsComplete := true
	forksComplete := true
	repoIDs := make(map[string]bool)
	cursors := make(map[string]bool)
	for {
		if page == nil || page.Nodes == nil || page.PageInfo == nil || page.PageInfo.HasNextPage == nil {
			return repositoryTotals{}, errors.New("GitHub GraphQL repository page is incomplete")
		}
		if total == nil || page.TotalCount == nil || *page.TotalCount != *total || *total < 0 {
			return repositoryTotals{}, errors.New("GitHub GraphQL repository count changed or is missing")
		}
		received += int64(len(page.Nodes))
		for _, repo := range page.Nodes {
			if repo == nil || repo.ID == "" {
				complete = false
				continue
			}
			if repoIDs[repo.ID] {
				return repositoryTotals{}, errors.New("GitHub GraphQL repeatedly returned a repository")
			}
			repoIDs[repo.ID] = true
			// Keep the ownership and public/non-fork filters even if the API
			// returns a node outside the requested set.
			if (repo.Visibility != "" && repo.Visibility != "PUBLIC") ||
				(repo.IsFork != nil && *repo.IsFork) ||
				(repo.Owner != nil && repo.Owner.Login != "" && !strings.EqualFold(repo.Owner.Login, username)) {
				continue
			}
			if repo.Visibility == "" || repo.IsFork == nil || repo.Owner == nil || repo.Owner.Login == "" {
				complete = false
				continue
			}
			publicRepos++
			if repo.StargazerCount == nil || *repo.StargazerCount < 0 {
				starsComplete = false
			} else if *repo.StargazerCount > math.MaxInt64-stars {
				return repositoryTotals{}, errors.New("GitHub GraphQL star total exceeds the supported range")
			} else {
				stars += *repo.StargazerCount
			}
			if repo.ForkCount == nil || *repo.ForkCount < 0 {
				forksComplete = false
			} else if *repo.ForkCount > math.MaxInt64-forks {
				return repositoryTotals{}, errors.New("GitHub GraphQL fork total exceeds the supported range")
			} else {
				forks += *repo.ForkCount
			}
		}
		if received > *total {
			return repositoryTotals{}, errors.New("GitHub GraphQL returned more repositories than expected")
		}
		if !*page.PageInfo.HasNextPage {
			break
		}
		cursor := page.PageInfo.EndCursor
		if cursor == "" || cursors[cursor] || received == *total || len(page.Nodes) == 0 {
			return repositoryTotals{}, errors.New("GitHub GraphQL repository pagination did not advance")
		}
		cursors[cursor] = true
		var data profileResponse
		if err := c.query(ctx, repositoriesQuery, map[string]string{"login": username, "after": cursor}, &data); err != nil {
			return repositoryTotals{}, fmt.Errorf("fetch GitHub repository page: %w", err)
		}
		if data.User == nil || !strings.EqualFold(data.User.Login, username) {
			return repositoryTotals{}, errors.New("GitHub GraphQL repository page is missing the requested user")
		}
		page = data.User.Repositories
	}
	if received != *total {
		return repositoryTotals{}, errors.New("GitHub GraphQL returned fewer repositories than expected")
	}
	if !complete {
		return repositoryTotals{}, nil
	}
	result := repositoryTotals{publicRepos: &publicRepos}
	if starsComplete {
		result.stars = &stars
	}
	if forksComplete {
		result.forks = &forks
	}
	return result, nil
}
