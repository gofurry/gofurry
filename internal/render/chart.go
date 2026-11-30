package render

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

const (
	chartLeft   = 66.0
	chartRight  = 779.0
	chartTop    = 109.0
	chartBottom = 239.0
)

type axisTick struct {
	Position, Label string
}

type point struct {
	X, Y, Label string
}

type peakMarker struct {
	Point                         point
	Value, ValueX, ValueY, Anchor string
}

type segment struct {
	Line, Area string
}

type chart struct {
	Ticks, Months     []axisTick
	Segments          []segment
	Markers           []point
	Partial           *point
	Peak              *peakMarker
	AverageY          string
	Note, Description string
}

func newChart(report stats.Report) chart {
	var chart chart
	average := report.Activity.WeeklyAverage
	hasData := average != nil
	var maximum float64
	if average != nil {
		maximum = *average
	}
	partialDays := 0
	for _, bucket := range report.Activity.Buckets {
		if bucket.Total != nil {
			hasData = true
			maximum = max(maximum, float64(*bucket.Total))
		}
		if bucket.Partial {
			partialDays = int(bucket.End.Sub(bucket.Start)/(24*time.Hour)) + 1
		}
	}

	chart.Note, chart.Description = chartNotes(report.Activity.Status, partialDays, hasData)
	if !hasData {
		return chart
	}

	step, intervals := chartScale(maximum)
	ceiling := step * float64(intervals)
	for i := 0; i <= intervals; i++ {
		value := step * float64(i)
		chart.Ticks = append(chart.Ticks, axisTick{coordinate(chartY(value, ceiling)), tickLabel(value)})
	}
	chart.Months = monthTicks(report.Window)
	if average != nil {
		chart.AverageY = coordinate(chartY(*average, ceiling))
	}
	if peak := report.Activity.PeakWeek; peak != nil && peak.Total != nil {
		chart.Peak = makePeakMarker(*peak, report.Window, ceiling)
	}

	var points []point
	finishSegment := func() {
		switch len(points) {
		case 0:
		case 1:
			chart.Markers = append(chart.Markers, points[0])
		default:
			chart.Segments = append(chart.Segments, makeSegment(points))
		}
		points = points[:0]
	}

	for _, bucket := range report.Activity.Buckets {
		if bucket.Total == nil {
			finishSegment()
			continue
		}
		p := bucketPoint(bucket, report.Window, ceiling)
		if bucket.Partial {
			chart.Partial = &p
			continue
		}
		points = append(points, p)
	}
	finishSegment()
	return chart
}

func bucketDates(bucket stats.Bucket) string {
	dates := bucket.Start.Format(time.DateOnly)
	if !bucket.Start.Equal(bucket.End) {
		dates += " – " + bucket.End.Format(time.DateOnly)
	}
	return dates
}

func bucketPoint(bucket stats.Bucket, window stats.Window, ceiling float64) point {
	return point{
		X:     coordinate(chartX(bucket.End, window)),
		Y:     coordinate(chartY(float64(*bucket.Total), ceiling)),
		Label: fmt.Sprintf("%s UTC: %s contributions", bucketDates(bucket), count(bucket.Total)),
	}
}

func makePeakMarker(bucket stats.Bucket, window stats.Window, ceiling float64) *peakMarker {
	p := bucketPoint(bucket, window, ceiling)
	value := count(bucket.Total)
	x := chartX(bucket.End, window)
	y := chartY(float64(*bucket.Total), ceiling)
	valueX, anchor := x, "middle"
	halfWidth := float64(len(value)) * 3.5
	switch {
	case x-halfWidth < chartLeft:
		valueX, anchor = x+8, "start"
	case x+halfWidth > chartRight:
		valueX, anchor = x-8, "end"
	}
	return &peakMarker{Point: p, Value: value, ValueX: coordinate(valueX), ValueY: coordinate(y - 9), Anchor: anchor}
}

func chartNotes(status stats.ActivityStatus, partialDays int, hasData bool) (string, string) {
	var note string
	description := "There are no complete calendar buckets to plot."
	if hasData {
		description = "The line shows totals in consecutive seven-day buckets ending on the final date."
	}
	if partialDays > 0 && hasData {
		days := "days"
		if partialDays == 1 {
			days = "day"
		}
		description += fmt.Sprintf(" The first bucket covers %d %s and is shown separately when available.", partialDays, days)
	}

	switch status {
	case stats.ActivityMissingDays:
		if hasData {
			note = "Gaps indicate missing dates"
		}
		description += " Calendar dates are missing or unavailable."
	case stats.ActivityMissingTotal:
		note = "Calendar total unavailable"
		description += " GitHub did not provide a calendar total for cross-checking."
	case stats.ActivityTotalMismatch:
		note = "Calendar total mismatch"
		description += " The daily calendar sum differs from GitHub's reported total."
	}
	return note, description
}

// chartScale chooses a whole-number step of 1, 2, 5, or 10 at a power of ten.
func chartScale(peak float64) (float64, int) {
	maximum := max(1, peak)
	target := math.Ceil(maximum / 4)
	magnitude := math.Pow10(int(math.Floor(math.Log10(target))))
	step := magnitude
	for _, factor := range [...]float64{1, 2, 5, 10} {
		step = magnitude * factor
		if step >= target {
			break
		}
	}
	return step, int(math.Ceil(maximum / step))
}

func tickLabel(value float64) string {
	if value >= 1e15 {
		mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(value, 'e', 1, 64), "e+")
		return strings.TrimSuffix(mantissa, ".0") + "e" + exponent
	}
	for _, magnitude := range [...]struct {
		Value  float64
		Suffix string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if value >= magnitude.Value {
			number := strconv.FormatFloat(value/magnitude.Value, 'f', 1, 64)
			return strings.TrimSuffix(number, ".0") + magnitude.Suffix
		}
	}
	return strconv.FormatFloat(value, 'f', 0, 64)
}

func chartX(date time.Time, window stats.Window) float64 {
	days := window.End.Sub(window.Start)
	if days <= 0 {
		return chartLeft
	}
	return chartLeft + float64(date.Sub(window.Start))/float64(days)*(chartRight-chartLeft)
}

func chartY(value, ceiling float64) float64 {
	return chartBottom - value/ceiling*(chartBottom-chartTop)
}

func coordinate(value float64) string {
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func monthTicks(window stats.Window) []axisTick {
	var labels []axisTick
	for month := time.Date(window.Start.Year(), window.Start.Month(), 1, 0, 0, 0, 0, time.UTC); !month.After(window.End); {
		next := month.AddDate(0, 1, 0)
		first, last := month, next.AddDate(0, 0, -1)
		if first.Before(window.Start) {
			first = window.Start
		}
		if last.After(window.End) {
			last = window.End
		}
		left, right := chartX(first, window), chartX(last, window)
		if right-left >= 30 {
			labels = append(labels, axisTick{coordinate((left + right) / 2), month.Format("Jan")})
		}
		month = next
	}
	return labels
}

func makeSegment(points []point) segment {
	var line strings.Builder
	for i, point := range points {
		command := " L "
		if i == 0 {
			command = "M "
		}
		line.WriteString(command + point.X + " " + point.Y)
	}
	path := line.String()
	base := coordinate(chartBottom)
	return segment{Line: path, Area: path + " L " + points[len(points)-1].X + " " + base +
		" L " + points[0].X + " " + base + " Z"}
}
