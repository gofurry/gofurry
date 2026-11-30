package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	endpoint        = "https://api.github.com/graphql"
	requestTimeout  = 15 * time.Second
	maxAttempts     = 3
	maxRetryDelay   = 3 * time.Second
	maxResponseSize = 2 << 20
	noRetry         = -1
)

type Client struct {
	token    string
	endpoint string
	http     *http.Client
}

// NewClient accepts a credential restricted to information safe for a public profile.
func NewClient(token string) *Client {
	return &Client{
		token:    strings.TrimSpace(token),
		endpoint: endpoint,
		http: &http.Client{
			Timeout: requestTimeout,
			// Never send a credential or GraphQL payload to a redirect target.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type response struct {
	Data   json.RawMessage
	Errors []struct {
		Message    string
		Type       string
		Extensions struct {
			Type string
			Code string
		}
	}
}

func (r response) rateLimited() bool {
	for _, failure := range r.Errors {
		for _, code := range []string{failure.Type, failure.Extensions.Type, failure.Extensions.Code} {
			switch strings.ToUpper(code) {
			case "RATE_LIMITED", "RATE_LIMIT", "SECONDARY_RATE_LIMIT", "ABUSE_DETECTED":
				return true
			}
		}
		if rateLimitMessage(failure.Message) {
			return true
		}
	}
	return false
}

func rateLimitMessage(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "rate limit") || strings.Contains(message, "abuse detection")
}

func (c *Client) query(ctx context.Context, query string, variables, dest any) error {
	payload, err := json.Marshal(struct {
		Query     string `json:"query"`
		Variables any    `json:"variables,omitempty"`
	}{Query: query, Variables: variables})
	if err != nil {
		return errors.New("encode GitHub GraphQL request")
	}
	for attempt := 0; ; attempt++ {
		backoff := 250 * time.Millisecond << attempt
		delay, err := c.send(ctx, payload, dest, backoff)
		if err == nil || attempt+1 == maxAttempts || delay < 0 || delay > maxRetryDelay {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Client) send(ctx context.Context, payload []byte, dest any, backoff time.Duration) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return noRetry, errors.New("build GitHub GraphQL request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "gofurry-profile-stats")

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return noRetry, ctx.Err()
		}
		return backoff, errors.New("GitHub GraphQL HTTP request failed")
	}
	defer resp.Body.Close()
	if !publicScopes(resp.Header.Values("X-OAuth-Scopes")) {
		return noRetry, errors.New("GitHub token has OAuth scopes beyond public repository access")
	}
	if resp.StatusCode != http.StatusOK {
		return httpFailure(resp, backoff)
	}

	body, err := readBody(resp.Body)
	if err != nil {
		return backoff, err
	}
	var result response
	if err := json.Unmarshal(body, &result); err != nil {
		return noRetry, errors.New("invalid GitHub GraphQL JSON response")
	}
	if len(result.Errors) != 0 {
		if result.rateLimited() || resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return rateLimitDelay(resp.Header, time.Now(), backoff), errors.New("GitHub GraphQL rate limit exceeded")
		}
		// API error messages can contain request input and resource identifiers.
		return noRetry, fmt.Errorf("GitHub GraphQL returned %d error(s)", len(result.Errors))
	}
	if len(result.Data) == 0 || bytes.Equal(result.Data, []byte("null")) {
		return noRetry, errors.New("GitHub GraphQL response is missing data")
	}
	if err := json.Unmarshal(result.Data, dest); err != nil {
		return noRetry, errors.New("invalid GitHub GraphQL response data")
	}
	return noRetry, nil
}

func httpFailure(resp *http.Response, backoff time.Duration) (time.Duration, error) {
	now := time.Now()
	status := resp.StatusCode
	if status == http.StatusTooManyRequests ||
		(status == http.StatusForbidden && forbiddenRateLimit(resp)) {
		return rateLimitDelay(resp.Header, now, backoff), fmt.Errorf("GitHub GraphQL rate limit exceeded (HTTP %d)", status)
	}
	err := fmt.Errorf("GitHub GraphQL returned HTTP %d", status)
	switch status {
	case http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		delay, _ := retryAfter(resp.Header.Get("Retry-After"), now)
		return max(backoff, delay), err
	default:
		return noRetry, err
	}
}

func forbiddenRateLimit(resp *http.Response) bool {
	if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
		return true
	}
	body, err := readBody(resp.Body)
	if err != nil {
		return false
	}
	var result struct{ Message string }
	return json.Unmarshal(body, &result) == nil && rateLimitMessage(result.Message)
}

func rateLimitDelay(header http.Header, now time.Time, backoff time.Duration) time.Duration {
	delay, hasRetryAfter := retryAfter(header.Get("Retry-After"), now)
	if header.Get("X-RateLimit-Remaining") == "0" {
		reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64)
		if err != nil || reset <= 0 {
			return noRetry
		}
		return max(backoff, delay, time.Unix(reset, 0).Sub(now))
	}
	if hasRetryAfter {
		return max(backoff, delay)
	}
	// GitHub recommends waiting at least a minute when no timing is known.
	return noRetry
}

func retryAfter(value string, now time.Time) (time.Duration, bool) {
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		// A delay beyond our budget is never slept, so avoid overflow converting it.
		if seconds > uint64(maxRetryDelay/time.Second) {
			return maxRetryDelay + time.Second, true
		}
		return time.Duration(seconds) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		return at.Sub(now), true
	}
	return 0, false
}

func readBody(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseSize+1))
	if err != nil {
		return nil, errors.New("read GitHub GraphQL response")
	}
	if len(data) > maxResponseSize {
		return nil, errors.New("GitHub GraphQL response exceeds the size limit")
	}
	return data, nil
}

func publicScopes(headers []string) bool {
	for _, header := range headers {
		for _, scope := range strings.Split(header, ",") {
			switch strings.TrimSpace(scope) {
			case "", "public_repo":
			default:
				return false
			}
		}
	}
	return true
}
