package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

const credentialFixture = `{"data":{"rateLimit":{"remaining":1000}}}`

type testRequest struct {
	Query     string
	Variables map[string]string
}

func clientFor(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewClient("synthetic-credential")
	client.endpoint = server.URL
	return client
}

func testWindow() stats.Window {
	return stats.Window{
		Start: time.Date(2024, time.March, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2025, time.February, 28, 0, 0, 0, 0, time.UTC),
	}
}

func TestFetchProfileAndAllRepositoryPages(t *testing.T) {
	var pages atomic.Int32
	client := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer synthetic-credential" {
			t.Error("incorrect GraphQL HTTP request")
		}
		var request testRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch pages.Add(1) {
		case 1:
			if request.Query != preflightQuery {
				t.Error("missing credential check")
			}
			w.Header().Set("X-OAuth-Scopes", "public_repo")
			fmt.Fprint(w, credentialFixture)
		case 2:
			for _, field := range []string{
				"pullRequests(first: 1) { totalCount }",
				"issues(first: 1) { totalCount }",
				"followers(first: 1) { totalCount }",
				"totalPullRequestContributions",
				"totalIssueContributions",
				"totalRepositoryContributions",
				"restrictedContributionsCount",
			} {
				if !strings.Contains(request.Query, field) {
					t.Errorf("profile query missing %q", field)
				}
			}
			verifyRepositoryFilters(t, request.Query)
			want := map[string]string{"login": "Sample", "from": "2024-03-01T00:00:00Z", "to": "2025-02-28T23:59:59.999999999Z"}
			for name, value := range want {
				if request.Variables[name] != value {
					t.Errorf("%s = %q, want %q", name, request.Variables[name], value)
				}
			}
			fmt.Fprint(w, `{"data":{"user":{"login":"sample",
				"pullRequests":{"totalCount":21},"issues":{"totalCount":0},"followers":{"totalCount":83},
				"contributionsCollection":{"totalCommitContributions":17,
					"totalRepositoriesWithContributedCommits":3,"totalPullRequestReviewContributions":11,
					"totalPullRequestContributions":7,"totalIssueContributions":0,"totalRepositoryContributions":2,
					"restrictedContributionsCount":6,
					"contributionCalendar":{"totalContributions":12,"weeks":[
						{"contributionDays":[{"date":"2024-03-01","contributionCount":0}]},
						{"contributionDays":[{"date":"2024-03-02","contributionCount":12}]}
					]}},
				"repositories":{"totalCount":5,"pageInfo":{"hasNextPage":true,"endCursor":"next-page"},"nodes":[
					{"id":"1","visibility":"PUBLIC","isFork":false,"owner":{"login":"sample"},"stargazerCount":42,"forkCount":13},
					{"id":"2","visibility":"PUBLIC","isFork":true,"owner":{"login":"sample"},"stargazerCount":99,"forkCount":99},
					{"id":"3","visibility":"PUBLIC","isFork":false,"owner":{"login":"organization"},"stargazerCount":99,"forkCount":99}
				]}}}}`)
		case 3:
			verifyRepositoryFilters(t, request.Query)
			if request.Variables["login"] != "Sample" || request.Variables["after"] != "next-page" {
				t.Errorf("incorrect pagination variables: %v", request.Variables)
			}
			fmt.Fprint(w, `{"data":{"user":{"login":"sample",
				"repositories":{"totalCount":5,"pageInfo":{"hasNextPage":false},"nodes":[
					{"id":"4","visibility":"PRIVATE","isFork":false,"owner":{"login":"sample"},"stargazerCount":99,"forkCount":99},
					{"id":"5","visibility":"PUBLIC","isFork":false,"isArchived":true,"owner":{"login":"Sample"},"stargazerCount":8,"forkCount":2}
				]}}}}`)
		default:
			t.Error("unexpected extra request")
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	got, err := client.Fetch(t.Context(), "Sample", testWindow())
	if err != nil {
		t.Fatal(err)
	}
	if pages.Load() != 3 {
		t.Fatalf("requests = %d, want 3", pages.Load())
	}
	metrics := []struct {
		name string
		got  *int64
		want int64
	}{
		{"stars", got.Stars, 50},
		{"pull requests", got.PullRequests, 21},
		{"issues", got.Issues, 0},
		{"forks", got.Forks, 15},
		{"followers", got.Followers, 83},
		{"public repositories", got.PublicRepos, 2},
		{"commits", got.Commits, 17},
		{"repositories", got.Repositories, 3},
		{"reviews", got.CodeReviews, 11},
		{"contributed pull requests", got.ContributedPullRequests, 7},
		{"opened issues", got.OpenedIssues, 0},
		{"created repositories", got.CreatedRepos, 2},
		{"calendar", got.CalendarTotal, 12},
		{"restricted contributions", got.RestrictedContributions, 6},
	}
	for _, metric := range metrics {
		if metric.got == nil || *metric.got != metric.want {
			t.Errorf("incorrect %s, want %d", metric.name, metric.want)
		}
	}
	if len(got.Days) != 2 || got.Days[0].Date != "2024-03-01" || got.Days[0].Count == nil || *got.Days[0].Count != 0 ||
		got.Days[1].Date != "2024-03-02" || got.Days[1].Count == nil || *got.Days[1].Count != 12 {
		t.Errorf("incorrect parsed calendar: %+v", got.Days)
	}
}

func verifyRepositoryFilters(t *testing.T, query string) {
	t.Helper()
	for _, fragment := range []string{"ownerAffiliations: [OWNER]", "visibility: PUBLIC", "isFork: false", "stargazerCount", "forkCount"} {
		if !strings.Contains(query, fragment) {
			t.Errorf("query missing %q", fragment)
		}
	}
	if strings.Contains(query, "starredRepositories") || strings.Contains(query, "nameWithOwner") || strings.Contains(query, "isArchived:") {
		t.Error("query includes fields outside the statistics contract")
	}
}

func TestMissingValuesAndInvalidPagination(t *testing.T) {
	for _, test := range []struct {
		name        string
		page        string
		error       string
		stars       int64
		forks       int64
		publicRepos int64
	}{
		{"empty repository list is zero", `{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}`, "", 0, 0, 0},
		{"missing star count is unavailable", `{"totalCount":1,"pageInfo":{"hasNextPage":false},"nodes":[{"id":"1","visibility":"PUBLIC","isFork":false,"owner":{"login":"sample"},"forkCount":0}]}`, "", -1, 0, 1},
		{"missing fork count is unavailable", `{"totalCount":1,"pageInfo":{"hasNextPage":false},"nodes":[{"id":"1","visibility":"PUBLIC","isFork":false,"owner":{"login":"sample"},"stargazerCount":0}]}`, "", 0, -1, 1},
		{"unknown eligibility makes repository totals unavailable", `{"totalCount":1,"pageInfo":{"hasNextPage":false},"nodes":[{"id":"1","isFork":false,"owner":{"login":"sample"},"stargazerCount":0,"forkCount":0}]}`, "", -1, -1, -1},
		{"missing repository connection", `null`, "", -1, -1, -1},
		{"missing cursor", `{"totalCount":2,"pageInfo":{"hasNextPage":true},"nodes":[null]}`, "pagination did not advance", -1, -1, -1},
		{"truncated traversal", `{"totalCount":1,"pageInfo":{"hasNextPage":false},"nodes":[]}`, "fewer repositories", -1, -1, -1},
		{"duplicate repository", `{"totalCount":2,"pageInfo":{"hasNextPage":false},"nodes":[{"id":"1"},{"id":"1"}]}`, "repeatedly returned", -1, -1, -1},
		{"missing pagination data", `{"totalCount":1,"nodes":[]}`, "page is incomplete", -1, -1, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				var request testRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if request.Query == preflightQuery {
					fmt.Fprint(w, credentialFixture)
					return
				}
				fmt.Fprintf(w, `{"data":{"user":{"login":"sample","repositories":%s,"contributionsCollection":{"contributionCalendar":{"weeks":[{"contributionDays":[{"date":"2024-03-01"}]}]}}}}}`, test.page)
			})
			got, err := client.Fetch(t.Context(), "sample", testWindow())
			if test.error != "" {
				if err == nil || !strings.Contains(err.Error(), test.error) {
					t.Fatalf("got error %v, want %q", err, test.error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, metric := range []struct {
				name string
				got  *int64
				want int64
			}{
				{"stars", got.Stars, test.stars},
				{"forks", got.Forks, test.forks},
				{"public repositories", got.PublicRepos, test.publicRepos},
			} {
				if metric.want == -1 {
					if metric.got != nil {
						t.Errorf("%s should be unavailable, got %d", metric.name, *metric.got)
					}
				} else if metric.got == nil || *metric.got != metric.want {
					t.Errorf("incorrect %s, want %d", metric.name, metric.want)
				}
			}
			if got.Issues != nil || got.CodeReviews != nil || got.CalendarTotal != nil ||
				got.Followers != nil || got.ContributedPullRequests != nil || got.OpenedIssues != nil || got.CreatedRepos != nil ||
				len(got.Days) != 1 || got.Days[0].Count != nil {
				t.Errorf("missing field became a value: %+v", got)
			}
		})
	}
}

func TestHTTPAndGraphQLErrors(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  int
		header  http.Header
		body    string
		first   bool
		want    string
		retries int32
	}{
		{"bad credentials", 401, nil, "", false, "HTTP 401", 1},
		{"forbidden", 403, nil, `{"message":"Resource not accessible"}`, false, "HTTP 403", 1},
		{"secondary rate limit", 403, nil, `{"message":"You exceeded a secondary rate limit"}`, false, "rate limit exceeded", 1},
		{"retry server error", 503, nil, "", true, "", 2},
		{"bounded server retries", 502, nil, "", false, "HTTP 502", 3},
		{"bounded rate limit wait", 429, http.Header{"Retry-After": {"120"}}, "", false, "rate limit exceeded", 1},
		{"retry short rate limit", 429, http.Header{"Retry-After": {"0"}}, "", true, "", 2},
		{"invalid JSON", 200, nil, `{"data":`, false, "invalid GitHub GraphQL JSON", 1},
		{"missing data", 200, nil, `{"data":null}`, false, "missing data", 1},
		{"partial data with GraphQL error", 200, nil, `{"data":{"x":1},"errors":[{"message":"synthetic-credential should remain private"}]}`, false, "returned 1 error(s)", 1},
		{"GraphQL rate limited", 200, nil, `{"errors":[{"type":"RATE_LIMITED"}]}`, false, "rate limit exceeded", 1},
		{"GraphQL rate limit then success", 200, http.Header{"Retry-After": {"0"}}, `{"errors":[{"extensions":{"code":"RATE_LIMITED"}}]}`, true, "", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			client := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > 1 && test.first {
					fmt.Fprint(w, credentialFixture)
					return
				}
				for key, values := range test.header {
					w.Header()[key] = values
				}
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			})
			var result any
			err := client.query(t.Context(), preflightQuery, nil, &result)
			switch {
			case test.want == "" && err != nil:
				t.Fatal(err)
			case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "synthetic-credential")):
				t.Fatalf("got error %v, want %q with no response payload", err, test.want)
			}
			if calls.Load() != test.retries {
				t.Errorf("got %d attempts, want %d", calls.Load(), test.retries)
			}
		})
	}
}

func TestCredentialScopeGuard(t *testing.T) {
	var calls atomic.Int32
	client := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-OAuth-Scopes", "public_repo, read:user")
		fmt.Fprint(w, credentialFixture)
	})
	_, err := client.Fetch(t.Context(), "sample", testWindow())
	if err == nil || !strings.Contains(err.Error(), "OAuth scopes") || calls.Load() != 1 {
		t.Errorf("broad scope should fail before reading any user data, got %v and %d request(s)", err, calls.Load())
	}
}

func TestRedirectAndCancellation(t *testing.T) {
	var calls atomic.Int32
	client := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	})
	var result any
	err := client.query(t.Context(), preflightQuery, nil, &result)
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") || calls.Load() != 1 {
		t.Errorf("client should reject redirects, got %v and %d request(s)", err, calls.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.query(ctx, preflightQuery, nil, &result); err != context.Canceled {
		t.Errorf("canceled request returned %v", err)
	}
}

func TestRateLimitReset(t *testing.T) {
	now := time.Unix(1_000, 0)
	header := make(http.Header)
	header.Set("X-RateLimit-Remaining", "0")
	header.Set("X-RateLimit-Reset", "1002")
	if got := rateLimitDelay(header, now, time.Second); got != 2*time.Second {
		t.Errorf("retry delay = %s, want 2s", got)
	}
	header.Set("Retry-After", now.Add(3*time.Second).UTC().Format(http.TimeFormat))
	if got := rateLimitDelay(header, now, time.Second); got != 3*time.Second {
		t.Errorf("retry delay with both headers = %s, want 3s", got)
	}
}
