// This temporary program compares public calendar tooltips with the read-only
// Actions view. It prints only aggregate totals and bounded date differences.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/github"
	"github.com/gofurry/gofurry/internal/stats"
)

const windowDays = 365

func main() {
	if err := compare(); err != nil {
		fmt.Fprintln(os.Stderr, "profile calendar comparison:", err)
		os.Exit(1)
	}
}

func compare() error {
	end, err := time.Parse(time.DateOnly, os.Getenv("WINDOW_END"))
	if err != nil || end.Year() < 2 || end.After(stats.NewWindow(time.Now()).End) {
		return errors.New("WINDOW_END must be the final complete UTC date of the comparison window")
	}
	window := stats.WindowEnding(end)
	var public []*int64
	if err := json.Unmarshal([]byte(os.Getenv("PUBLIC_CALENDAR_COUNTS")), &public); err != nil || len(public) != windowDays {
		return errors.New("PUBLIC_CALENDAR_COUNTS must be an array of 365 integer counts")
	}
	var publicTotal int64
	for _, count := range public {
		if count == nil || *count < 0 || *count > math.MaxInt64-publicTotal {
			return errors.New("PUBLIC_CALENDAR_COUNTS contains a missing, negative, or overflowing count")
		}
		publicTotal += *count
	}
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		return errors.New("GITHUB_TOKEN is required")
	}
	ctx := context.Background()
	client := github.NewClient(token)
	input, err := client.Fetch(ctx, "gofurry", window)
	if err != nil {
		return err
	}
	report, err := stats.Build(window, input)
	if err != nil {
		return err
	}
	api := make(map[string]*int64, len(input.Days))
	for _, day := range input.Days {
		api[day.Date] = day.Count
	}
	var pairs strings.Builder
	var discrepantDates []time.Time
	var missing, differing int
	var apiTotal int64
	for i, expected := range public {
		date := window.Start.AddDate(0, 0, i)
		day := date.Format(time.DateOnly)
		actual := api[day]
		if actual == nil {
			missing++
		} else {
			apiTotal += *actual
			if *actual == *expected {
				continue
			}
		}
		differing++
		discrepantDates = append(discrepantDates, date)
		if differing <= 50 {
			fmt.Fprintf(&pairs, "| %s | %d | %s |\n", day, *expected, formatted(actual))
		}
	}
	var summary strings.Builder
	fmt.Fprintln(&summary, "## Anonymous public calendar and read-only Actions comparison")
	fmt.Fprintf(&summary, "\nUTC window %s through %s inclusive.\n\n", window.Start.Format(time.DateOnly), end.Format(time.DateOnly))
	fmt.Fprintf(&summary, "- Public total %d. Sum of Actions daily counts %d. GitHub GraphQL calendar total %s.\n", publicTotal, apiTotal, formatted(input.CalendarTotal))
	fmt.Fprintf(&summary, "- API-reported restricted contributions %s. Calendar reconciliation %s.\n", formatted(input.RestrictedContributions), report.Activity.Status)
	fmt.Fprintf(&summary, "- %d of 365 dates differ, including %d unavailable Actions dates.\n", differing, missing)
	if differing > 0 {
		fmt.Fprintln(&summary, "\n| UTC date | Anonymous public count | Read-only Actions count |\n| --- | ---: | ---: |")
		summary.WriteString(pairs.String())
		if differing > 50 {
			fmt.Fprintf(&summary, "\nFirst 50 differences shown. %d additional differences omitted.\n", differing-50)
		}
	}
	if differing > 0 && differing <= 10 {
		fmt.Fprintf(&summary, "\n365-day read-only Actions PR review count: %s.\n", formatted(input.CodeReviews))
		fmt.Fprintln(&summary, "\n| UTC date | Single-day Actions calendar total | Single-day Actions PR review count |\n| --- | ---: | ---: |")
		for _, date := range discrepantDates {
			day, err := client.Fetch(ctx, "gofurry", stats.Window{Start: date, End: date})
			if err != nil {
				return fmt.Errorf("check aggregate review coverage on %s: %w", date.Format(time.DateOnly), err)
			}
			fmt.Fprintf(&summary, "| %s | %s | %s |\n", date.Format(time.DateOnly), formatted(day.CalendarTotal), formatted(day.CodeReviews))
		}
	}
	body := summary.String()
	fmt.Print(body)
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return errors.New("cannot open the GitHub Actions summary")
		}
		_, err = file.WriteString(body + "\n")
		if errors.Join(err, file.Close()) != nil {
			return errors.New("cannot append the GitHub Actions summary")
		}
	}
	return nil
}

func formatted(count *int64) string {
	if count == nil {
		return "Unavailable"
	}
	return strconv.FormatInt(*count, 10)
}
