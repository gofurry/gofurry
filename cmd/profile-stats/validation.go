package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

type verificationMetric struct {
	name  string
	value *int64
}

func publicationMetrics(report stats.Report) [12]verificationMetric {
	return [12]verificationMetric{
		{"Overview · Stars earned", report.Stars},
		{"Overview · Forks received", report.Forks},
		{"Overview · Followers", report.Followers},
		{"Overview · Public repos", report.PublicRepos},
		{"Overview · Pull requests", report.PullRequests},
		{"Overview · Issues", report.Issues},
		{"Contributions · Commits", report.Commits},
		{"Contributions · Pull requests", report.ContributedPullRequests},
		{"Contributions · Code reviews", report.CodeReviews},
		{"Contributions · Repos committed", report.Repositories},
		{"Contributions · Issues opened", report.OpenedIssues},
		{"Contributions · Repos created", report.CreatedRepos},
	}
}

func completeBuckets(activity stats.Activity) (full, partial int) {
	for _, bucket := range activity.Buckets {
		if bucket.Total == nil {
			continue
		}
		if bucket.Partial {
			partial++
		} else {
			full++
		}
	}
	return full, partial
}

func verifyPublicationData(report stats.Report) error {
	var problems []string
	for _, metric := range publicationMetrics(report) {
		if metric.value == nil {
			problems = append(problems, metric.name+" unavailable")
		}
	}
	activity := report.Activity
	if activity.Status != stats.ActivityComplete {
		problems = append(problems, "calendar verification: "+string(activity.Status))
	}
	if activity.Total == nil || activity.ActiveDays == nil || activity.WeeklyAverage == nil ||
		activity.PeakWeek == nil || activity.PeakWeek.Total == nil {
		problems = append(problems, "activity summary incomplete")
	}
	if full, partial := completeBuckets(activity); full != 52 || partial != 1 {
		problems = append(problems, fmt.Sprintf("calendar coverage: %d/52 complete weeks, %d/1 partial bucket", full, partial))
	}
	if len(problems) > 0 {
		return fmt.Errorf("publication verification failed: %s", strings.Join(problems, "; "))
	}
	return nil
}

func publicationSummary(input stats.Input, report stats.Report, verificationErr error, svgChecked bool) string {
	start := report.Window.Start.Format(time.DateOnly)
	end := report.Window.End.Format(time.DateOnly)
	var knownDays, zeroDays, paddingDays int
	var knownTotal, returnedTotal int64
	for _, day := range input.Days {
		if day.Count == nil {
			continue
		}
		returnedTotal += *day.Count
		if day.Date < start || day.Date > end {
			paddingDays++
			continue
		}
		knownDays++
		knownTotal += *day.Count
		if *day.Count == 0 {
			zeroDays++
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## Profile statistics verification\n\nUTC window **%s through %s** (inclusive)\n\n", start, end)
	fmt.Fprintln(&b, "- GitHub GraphQL returned aggregate data.")
	if report.PublicRepos != nil {
		fmt.Fprintln(&b, "- Public repository pagination completed and eligibility was verified.")
	} else {
		fmt.Fprintln(&b, "- Public repository pagination or eligibility could not be confirmed.")
	}
	full, partial := completeBuckets(report.Activity)
	fmt.Fprintf(&b, "- Calendar coverage: %d / 365 known UTC days (%d explicit zero days), %d / 52 full weeks, %d / 1 initial partial bucket.\n", knownDays, zeroDays, full, partial)
	fmt.Fprintf(&b, "- Calendar totals: API %s, sum of known days in window %d, sum of all known returned days %d (%d outside the window).\n", formatVerificationCount(input.CalendarTotal), knownTotal, returnedTotal, paddingDays)
	fmt.Fprintf(&b, "- Calendar reconciliation: %s.\n", report.Activity.Status)
	fmt.Fprintf(&b, "- API-reported restricted contributions: %s. The count reflects GitHub's anonymous disclosure for this credential and the account's visibility settings.\n", formatVerificationCount(input.RestrictedContributions))
	if svgChecked {
		fmt.Fprintln(&b, "- All six SVGs passed XML, static resource, and sample data marker checks.")
	}
	if verificationErr == nil {
		fmt.Fprintln(&b, "- Data completeness checks passed.")
	} else {
		fmt.Fprintf(&b, "- %s.\n", verificationErr)
	}

	fmt.Fprintln(&b, "\n| Metric | Value |\n| --- | ---: |")
	for _, metric := range publicationMetrics(report) {
		fmt.Fprintf(&b, "| %s | %s |\n", metric.name, formatVerificationCount(metric.value))
	}
	activity := report.Activity
	fmt.Fprintf(&b, "| Activity · Total contributions | %s |\n", formatVerificationCount(activity.Total))
	fmt.Fprintf(&b, "| Activity · Active days | %s |\n", formatVerificationCount(activity.ActiveDays))
	weeklyAverage := "Unavailable"
	if activity.WeeklyAverage != nil {
		weeklyAverage = strconv.FormatFloat(*activity.WeeklyAverage, 'f', 1, 64)
	}
	fmt.Fprintf(&b, "| Activity · Weekly average | %s |\n", weeklyAverage)
	peak := "Unavailable"
	if week := activity.PeakWeek; week != nil && week.Total != nil {
		peak = fmt.Sprintf("%d (%s through %s UTC)", *week.Total, week.Start.Format(time.DateOnly), week.End.Format(time.DateOnly))
	}
	fmt.Fprintf(&b, "| Activity · Peak week | %s |\n\n", peak)
	return b.String()
}

func formatVerificationCount(value *int64) string {
	if value == nil {
		return "Unavailable"
	}
	return strconv.FormatInt(*value, 10)
}

func summarizeFailure(path string, window stats.Window, description string, err error) error {
	if path == "" {
		return err
	}
	body := fmt.Sprintf("## Profile statistics verification\n\nUTC window **%s through %s** (inclusive)\n\n%s\n\n",
		window.Start.Format(time.DateOnly), window.End.Format(time.DateOnly), description)
	return errors.Join(err, appendJobSummary(path, body))
}

func appendJobSummary(path, body string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("open GitHub Actions job summary: %w", err)
	}
	_, err = file.WriteString(body)
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("append GitHub Actions job summary: %w", err)
	}
	return nil
}
