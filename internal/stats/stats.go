// Package stats defines the profile metrics and aggregates daily contributions.
package stats

import (
	"fmt"
	"math"
	"time"
)

const (
	windowDays = 365
	weekDays   = 7
)

// Window contains the inclusive UTC dates covered by the rolling report.
type Window struct {
	Start time.Time
	End   time.Time
}

// NewWindow returns the preceding 365 complete UTC days as of now.
func NewWindow(now time.Time) Window {
	return WindowEnding(utcDate(now).AddDate(0, 0, -1))
}

// WindowEnding returns the 365-day window ending on the UTC date of end.
func WindowEnding(end time.Time) Window {
	end = utcDate(end)
	return Window{Start: end.AddDate(0, 0, 1-windowDays), End: end}
}

func utcDate(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// Input contains the aggregate counters and daily counts supplied by the source.
// A nil counter or day count represents unavailable data.
type Input struct {
	Stars         *int64 `json:"stars"`
	PullRequests  *int64 `json:"pullRequests"`
	Issues        *int64 `json:"issues"`
	Commits       *int64 `json:"commits"`
	Repositories  *int64 `json:"repositories"`
	CodeReviews   *int64 `json:"codeReviews"`
	CalendarTotal *int64 `json:"calendarTotal"`
	Days          []Day  `json:"days"`
}

type Day struct {
	Date  string `json:"date"`
	Count *int64 `json:"count"`
}

type Report struct {
	Window       Window
	Stars        *int64
	PullRequests *int64
	Issues       *int64
	Commits      *int64
	Repositories *int64
	CodeReviews  *int64
	Activity     Activity
}

type ActivityStatus string

const (
	ActivityComplete      ActivityStatus = "complete"
	ActivityMissingDays   ActivityStatus = "missing days"
	ActivityMissingTotal  ActivityStatus = "missing calendar total"
	ActivityTotalMismatch ActivityStatus = "calendar total mismatch"
)

type Activity struct {
	Total         *int64
	ActiveDays    *int64
	WeeklyAverage *float64
	Buckets       []Bucket
	Status        ActivityStatus
}

// Bucket covers consecutive calendar days. The first bucket contains only
// the days that precede the 52 full weeks. Total is nil if any date is unknown.
type Bucket struct {
	Start   time.Time
	End     time.Time
	Total   *int64
	Partial bool
}

// Build checks source data and computes activity over the selected UTC window.
func Build(window Window, input Input) (Report, error) {
	if expected := WindowEnding(window.End); !window.Start.Equal(expected.Start) || !window.End.Equal(expected.End) {
		return Report{}, fmt.Errorf("invalid statistics window: expected %d consecutive UTC days", windowDays)
	}
	window.Start = window.Start.UTC()
	window.End = window.End.UTC()

	for _, metric := range []struct {
		name  string
		value *int64
	}{
		{"stars", input.Stars},
		{"pull requests", input.PullRequests},
		{"issues", input.Issues},
		{"commits", input.Commits},
		{"repositories", input.Repositories},
		{"code reviews", input.CodeReviews},
		{"calendar total", input.CalendarTotal},
	} {
		if metric.value != nil && *metric.value < 0 {
			return Report{}, fmt.Errorf("%s cannot be negative", metric.name)
		}
	}

	activity, err := buildActivity(window, input.Days, input.CalendarTotal)
	if err != nil {
		return Report{}, err
	}
	return Report{
		Window:       window,
		Stars:        input.Stars,
		PullRequests: input.PullRequests,
		Issues:       input.Issues,
		Commits:      input.Commits,
		Repositories: input.Repositories,
		CodeReviews:  input.CodeReviews,
		Activity:     activity,
	}, nil
}

func buildActivity(window Window, days []Day, apiTotal *int64) (Activity, error) {
	counts := make(map[time.Time]*int64, len(days))
	var calendarSum int64
	calendarComplete := true
	for index, entry := range days {
		date, err := time.Parse(time.DateOnly, entry.Date)
		if err != nil {
			return Activity{}, fmt.Errorf("invalid calendar date at entry %d", index+1)
		}
		if _, exists := counts[date]; exists {
			return Activity{}, fmt.Errorf("duplicate calendar date %s", entry.Date)
		}
		counts[date] = entry.Count
		if entry.Count == nil {
			calendarComplete = false
			continue
		}
		if *entry.Count < 0 {
			return Activity{}, fmt.Errorf("negative calendar count for %s", entry.Date)
		}
		if *entry.Count > math.MaxInt64-calendarSum {
			return Activity{}, fmt.Errorf("calendar contribution total overflows int64")
		}
		calendarSum += *entry.Count
	}

	activity := Activity{Status: ActivityComplete}
	var total, activeDays int64
	var missingDays int
	for start := window.Start; !start.After(window.End); {
		daysInBucket := weekDays
		if start.Equal(window.Start) && windowDays%weekDays != 0 {
			daysInBucket = windowDays % weekDays
		}
		bucket := Bucket{
			Start:   start,
			End:     start.AddDate(0, 0, daysInBucket-1),
			Partial: daysInBucket < weekDays,
		}
		var bucketTotal int64
		bucketComplete := true
		for date := bucket.Start; !date.After(bucket.End); date = date.AddDate(0, 0, 1) {
			count := counts[date]
			if count == nil {
				bucketComplete = false
				missingDays++
				continue
			}
			bucketTotal += *count
			if *count > 0 {
				activeDays++
			}
		}
		if bucketComplete {
			bucket.Total = &bucketTotal
			total += bucketTotal
		}
		activity.Buckets = append(activity.Buckets, bucket)
		start = bucket.End.AddDate(0, 0, 1)
	}

	switch {
	case missingDays > 0:
		activity.Status = ActivityMissingDays
		return activity, nil
	case apiTotal == nil:
		activity.Status = ActivityMissingTotal
	case *apiTotal != total && (!calendarComplete || *apiTotal != calendarSum):
		activity.Status = ActivityTotalMismatch
		return activity, nil
	}

	// The API's total may describe the full returned calendar. Explicit days
	// outside the window can reconcile that total without entering our metrics.
	weeklyAverage := float64(total) / windowDays * weekDays
	activity.Total = &total
	activity.ActiveDays = &activeDays
	activity.WeeklyAverage = &weeklyAverage
	return activity, nil
}
