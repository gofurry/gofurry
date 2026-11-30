package stats

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWindowUsesCompleteUTCDays(t *testing.T) {
	china := time.FixedZone("UTC+8", 8*60*60)
	for _, test := range []struct {
		name       string
		now        time.Time
		start, end string
	}{
		{"UTC date differs from local date", time.Date(2024, 3, 1, 1, 0, 0, 0, china), "2023-03-01", "2024-02-28"},
		{"leap day included", time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC), "2023-03-02", "2024-02-29"},
		{"crosses into new year", time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC), "2025-01-02", "2026-01-01"},
		{"leap year has 366 days", time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC), "2024-01-02", "2024-12-31"},
	} {
		t.Run(test.name, func(t *testing.T) {
			window := NewWindow(test.now)
			if got := window.Start.Format(time.DateOnly); got != test.start {
				t.Errorf("start = %s, want %s", got, test.start)
			}
			if got := window.End.Format(time.DateOnly); got != test.end {
				t.Errorf("end = %s, want %s", got, test.end)
			}
			if window.End.Sub(window.Start) != 364*24*time.Hour || window.End.Location() != time.UTC {
				t.Errorf("window does not contain 365 complete UTC days: %+v", window)
			}
		})
	}
}

func TestActivityAlignsWeeklyBucketsToEnd(t *testing.T) {
	window := WindowEnding(time.Date(2024, 11, 30, 0, 0, 0, 0, time.UTC))
	days := zeroDays(window)
	days[0].Count = intValue(5)
	days[1].Count = intValue(2)
	days[364].Count = intValue(9)
	slices.Reverse(days) // Calendar rows need not be sorted.

	report, err := Build(window, Input{
		Stars: intValue(573_712_219), PullRequests: intValue(0), Issues: nil,
		Commits: intValue(30), Repositories: intValue(10), CodeReviews: intValue(7),
		Days: days, CalendarTotal: intValue(16),
	})
	if err != nil {
		t.Fatal(err)
	}
	activity := report.Activity
	if activity.Status != ActivityComplete {
		t.Fatalf("status = %q, want %q", activity.Status, ActivityComplete)
	}
	assertCount(t, "total", activity.Total, 16)
	assertCount(t, "active days", activity.ActiveDays, 3)
	if got, want := activity.WeeklyAverage, 112.0/365.0; got == nil || math.Abs(*got-want) > 1e-12 {
		t.Errorf("weekly average = %v, want %.5f", got, want)
	}
	assertCount(t, "stars", report.Stars, 573_712_219)
	assertCount(t, "pull requests", report.PullRequests, 0)
	if report.Issues != nil {
		t.Error("missing issues was changed to a known metric")
	}
	assertCount(t, "commits", report.Commits, 30)
	assertCount(t, "repositories with commits", report.Repositories, 10)
	assertCount(t, "code reviews", report.CodeReviews, 7)

	if len(activity.Buckets) != 53 {
		t.Fatalf("bucket count = %d, want 53", len(activity.Buckets))
	}
	first := activity.Buckets[0]
	if !first.Partial || first.Start != window.Start || first.End != window.Start {
		t.Errorf("first bucket = %+v, want one-day partial at %s", first, window.Start)
	}
	assertCount(t, "first bucket", first.Total, 5)
	assertCount(t, "second bucket", activity.Buckets[1].Total, 2)
	last := activity.Buckets[52]
	if last.End != window.End {
		t.Errorf("last bucket ends on %s, want %s", last.End, window.End)
	}
	assertCount(t, "last bucket", last.Total, 9)
	for index, bucket := range activity.Buckets[1:] {
		if bucket.Partial || bucket.Start != activity.Buckets[index].End.AddDate(0, 0, 1) ||
			bucket.End.Sub(bucket.Start) != 6*24*time.Hour {
			t.Errorf("bucket %d = %+v, want 7 contiguous days", index+1, bucket)
		}
	}
}

func TestActivityMissingDatesAndNullCounts(t *testing.T) {
	window := WindowEnding(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	days := zeroDays(window)
	days[8].Count = nil
	days = slices.Delete(days, 364, 365)

	report, err := Build(window, Input{Days: days, CalendarTotal: intValue(0)})
	if err != nil {
		t.Fatal(err)
	}
	activity := report.Activity
	if activity.Status != ActivityMissingDays || activity.Total != nil ||
		activity.ActiveDays != nil || activity.WeeklyAverage != nil {
		t.Errorf("missing days should suppress summary metrics: %+v", activity)
	}
	if activity.Buckets[2].Total != nil || activity.Buckets[52].Total != nil {
		t.Error("incomplete weeks should have no total")
	}
	if activity.PeakWeek != nil {
		t.Error("a missing full week should suppress the peak")
	}
	assertCount(t, "complete zero week", activity.Buckets[1].Total, 0)
}

func TestPeakWeekUsesOnlyCompleteSevenDayBuckets(t *testing.T) {
	window := WindowEnding(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	days := zeroDays(window)
	days[0].Count = intValue(100)
	days[1].Count = intValue(20)
	days[8].Count = intValue(7)
	days[14].Count = intValue(13)
	report, err := Build(window, Input{Days: days, CalendarTotal: intValue(140)})
	if err != nil {
		t.Fatal(err)
	}
	// The one-day bucket beats both full weeks. The later full week wins
	// the tie, regardless of the spread of contributions over its days.
	assertPeak(t, report.Activity.PeakWeek, window.Start.AddDate(0, 0, 14), 20)
}

func TestPeakWeekWithMissingInitialPartial(t *testing.T) {
	window := WindowEnding(time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC))
	days := zeroDays(window)
	days[364].Count = intValue(math.MaxInt64)
	days = days[1:]
	for _, test := range []struct {
		name  string
		total *int64
		known bool
	}{
		{"consistent API total", intValue(math.MaxInt64), true},
		{"missing API total", nil, true},
		{"impossibly low API total", intValue(math.MaxInt64 - 1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			report, err := Build(window, Input{Days: days, CalendarTotal: test.total})
			if err != nil {
				t.Fatal(err)
			}
			activity := report.Activity
			if activity.Status != ActivityMissingDays || activity.Total != nil || activity.Buckets[0].Total != nil {
				t.Error("missing partial should leave the first bucket and calendar total unavailable")
			}
			if test.known {
				assertPeak(t, activity.PeakWeek, window.End, math.MaxInt64)
			} else if activity.PeakWeek != nil {
				t.Error("API total smaller than known full weeks should suppress peak")
			}
		})
	}
}

func TestCalendarTotalChecks(t *testing.T) {
	window := WindowEnding(time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC))
	for _, test := range []struct {
		name   string
		total  *int64
		extra  []Day
		status ActivityStatus
	}{
		{"consistent all zero", intValue(0), nil, ActivityComplete},
		{"missing total with complete days", nil, nil, ActivityMissingTotal},
		{"unexpected nonzero total", intValue(1), nil, ActivityTotalMismatch},
		{
			"total includes explicit outside days", intValue(12), []Day{
				{window.Start.AddDate(0, 0, -1).Format(time.DateOnly), intValue(5)},
				{window.End.AddDate(0, 0, 1).Format(time.DateOnly), intValue(7)},
			}, ActivityComplete,
		},
		{
			"total excludes explicit outside days", intValue(0), []Day{
				{window.Start.AddDate(0, 0, -1).Format(time.DateOnly), intValue(5)},
			}, ActivityComplete,
		},
		{
			"unknown outside day cannot reconcile mismatch", intValue(5), []Day{
				{window.Start.AddDate(0, 0, -1).Format(time.DateOnly), intValue(5)},
				{window.End.AddDate(0, 0, 1).Format(time.DateOnly), nil},
			}, ActivityTotalMismatch,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			report, err := Build(window, Input{Days: append(zeroDays(window), test.extra...), CalendarTotal: test.total})
			if err != nil {
				t.Fatal(err)
			}
			activity := report.Activity
			if activity.Status != test.status {
				t.Errorf("status = %q, want %q", activity.Status, test.status)
			}
			for _, bucket := range activity.Buckets {
				assertCount(t, "zero bucket", bucket.Total, 0)
			}
			if test.status == ActivityTotalMismatch {
				if activity.Total != nil || activity.ActiveDays != nil || activity.WeeklyAverage != nil || activity.PeakWeek != nil {
					t.Error("mismatched calendar total should suppress summary metrics")
				}
				return
			}
			assertCount(t, "total", activity.Total, 0)
			assertCount(t, "active days", activity.ActiveDays, 0)
			if activity.WeeklyAverage == nil || *activity.WeeklyAverage != 0 {
				t.Error("complete zero days should produce a known zero average")
			}
			assertPeak(t, activity.PeakWeek, window.End, 0)
		})
	}
}

func TestExtendedCountersKeepIndependentValues(t *testing.T) {
	window := WindowEnding(time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC))
	var input Input
	decoder := json.NewDecoder(strings.NewReader(`{
		"forks": 1500,
		"followers": 0,
		"publicRepos": 28,
		"pullRequests": 200,
		"issues": 87,
		"contributedPullRequests": 41,
		"repositories": 7,
		"openedIssues": 16,
		"createdRepos": 3
	}`))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		t.Fatal(err)
	}
	report, err := Build(window, input)
	if err != nil {
		t.Fatal(err)
	}
	assertCount(t, "forks", report.Forks, 1500)
	assertCount(t, "followers", report.Followers, 0)
	assertCount(t, "public repositories", report.PublicRepos, 28)
	assertCount(t, "pull requests", report.PullRequests, 200)
	assertCount(t, "issues", report.Issues, 87)
	assertCount(t, "contributed pull requests", report.ContributedPullRequests, 41)
	assertCount(t, "repositories with commits", report.Repositories, 7)
	assertCount(t, "opened issues", report.OpenedIssues, 16)
	assertCount(t, "created repositories", report.CreatedRepos, 3)
	if report.Commits != nil || report.CodeReviews != nil {
		t.Error("omitted contribution counters should remain unavailable")
	}
}

func TestBuildRejectsMalformedInputs(t *testing.T) {
	window := WindowEnding(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	date := window.Start.Format(time.DateOnly)
	for _, test := range []struct {
		name, want string
		input      Input
	}{
		{"duplicate date", "duplicate calendar date", Input{Days: []Day{{date, nil}, {date, intValue(0)}}}},
		{"malformed date", "invalid calendar date", Input{Days: []Day{{"2023-02-29", intValue(0)}}}},
		{"negative day", "negative calendar count", Input{Days: []Day{{date, intValue(-1)}}}},
		{"negative metric", "stars cannot be negative", Input{Stars: intValue(-1)}},
		{"negative forks", "forks cannot be negative", Input{Forks: intValue(-1)}},
		{"negative followers", "followers cannot be negative", Input{Followers: intValue(-1)}},
		{"negative public repositories", "public repositories cannot be negative", Input{PublicRepos: intValue(-1)}},
		{"negative contributed pull requests", "contributed pull requests cannot be negative", Input{ContributedPullRequests: intValue(-1)}},
		{"negative opened issues", "opened issues cannot be negative", Input{OpenedIssues: intValue(-1)}},
		{"negative created repositories", "created repositories cannot be negative", Input{CreatedRepos: intValue(-1)}},
		{"negative API total", "calendar total cannot be negative", Input{CalendarTotal: intValue(-1)}},
		{"overflow", "overflows", Input{Days: []Day{
			{date, intValue(math.MaxInt64)}, {window.End.Format(time.DateOnly), intValue(1)},
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Build(window, test.input); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
	window.End = window.End.Add(time.Hour)
	if _, err := Build(window, Input{}); err == nil {
		t.Error("accepted a window ending mid-day")
	}
}

func zeroDays(window Window) []Day {
	var days []Day
	for date := window.Start; !date.After(window.End); date = date.AddDate(0, 0, 1) {
		days = append(days, Day{date.Format(time.DateOnly), intValue(0)})
	}
	return days
}

func intValue(value int64) *int64 {
	return &value
}

func assertCount(t *testing.T, label string, count *int64, want int64) {
	t.Helper()
	if count == nil {
		t.Errorf("%s is unavailable, want %d", label, want)
		return
	}
	if *count != want {
		t.Errorf("%s = %d, want %d", label, *count, want)
	}
}

func assertPeak(t *testing.T, peak *Bucket, end time.Time, total int64) {
	t.Helper()
	if peak == nil {
		t.Fatal("peak week is unavailable")
	}
	if peak.Partial || peak.End != end || peak.Start != end.AddDate(0, 0, -6) {
		t.Errorf("peak = %+v, want seven full days ending %s", peak, end.Format(time.DateOnly))
	}
	assertCount(t, "peak total", peak.Total, total)
}
