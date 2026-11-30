// Package render creates the six standalone profile statistics SVGs.
package render

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

//go:embed templates/*.svg
var source embed.FS

var templates = template.Must(template.ParseFS(source, "templates/*.svg"))

type theme struct {
	Name, Background, Border, Text, Muted string
	HeadingIcon, MetricIcon               string
	ChartLeft, ChartMiddle, ChartRight    string
	Area, Peak, Average, Grid             string
}

const lightAccent = "#1A7F37"

var themes = [...]theme{
	{
		Name: "light", Background: "#FFFFFF", Border: "#D0D7DE", Text: "#1F2328", Muted: "#656D76",
		HeadingIcon: lightAccent, MetricIcon: "#656D76",
		ChartLeft: lightAccent, ChartMiddle: lightAccent, ChartRight: lightAccent,
		Area: lightAccent, Peak: lightAccent, Average: "#8C959F", Grid: "#D8DEE4",
	},
	{
		Name: "dark", Background: "#0D1117", Border: "#30363D", Text: "#E6EDF3", Muted: "#8B949E",
		HeadingIcon: "#FBBF24", MetricIcon: "#E5A54B",
		ChartLeft: "#FBBF24", ChartMiddle: "#F59E0B", ChartRight: "#FB923C",
		Area: "#F59E0B", Peak: "#FBBF24", Average: "#8B949E", Grid: "#30363D",
	},
}

type metric struct {
	X, LabelX, LabelY, ValueY int
	Label, Icon, Value        string
	FontSize, TextLength      int
	Unavailable               bool
}

type metricSpec struct {
	Label, Icon string
	Count       *int64
}

type heading struct {
	Theme           theme
	ID, Title, Icon string
	Description     string
	Synthetic       bool
}

type card struct {
	heading
	Metrics []metric
	Period  string
}

type activityCard struct {
	heading
	Metrics []metric
	Chart   chart
}

// All renders a profile report for both color themes. Synthetic previews carry
// a visible sample label and may be shared without implying live GitHub data.
func All(report stats.Report, synthetic bool) (map[string][]byte, error) {
	period := fmt.Sprintf("%s – %s UTC", report.Window.Start.Format(time.DateOnly), report.Window.End.Format(time.DateOnly))
	overview := gridMetrics(
		metricSpec{"Stars earned", "star", report.Stars},
		metricSpec{"Forks received", "fork", report.Forks},
		metricSpec{"Followers", "followers", report.Followers},
		metricSpec{"Public repos", "repo", report.PublicRepos},
		metricSpec{"Pull requests", "pull", report.PullRequests},
		metricSpec{"Issues", "issue", report.Issues},
	)
	contributions := gridMetrics(
		metricSpec{"Commits", "commit", report.Commits},
		metricSpec{"Pull requests", "pull", report.ContributedPullRequests},
		metricSpec{"Code reviews", "review", report.CodeReviews},
		metricSpec{"Repos committed", "repo", report.Repositories},
		metricSpec{"Issues opened", "issue", report.OpenedIssues},
		metricSpec{"Repos created", "repo-plus", report.CreatedRepos},
	)
	peakCount, peakDescription := "", ""
	if peak := report.Activity.PeakWeek; peak != nil && peak.Total != nil {
		peakCount = count(peak.Total)
		peakDescription = " Peak week spans " + bucketDates(*peak) + " UTC."
	}
	activity := []metric{
		newMetric(20, 54, 80, 175, "Total contributions", "", count(report.Activity.Total), 23),
		newMetric(214, 54, 80, 175, "Active days", "", count(report.Activity.ActiveDays), 23),
		newMetric(408, 54, 80, 175, "Weekly average", "", average(report.Activity.WeeklyAverage), 23),
		newMetric(602, 54, 80, 175, "Peak week", "", peakCount, 23),
	}
	graph := newChart(report)
	sourceNote := ""
	if synthetic {
		sourceNote = " Sample data."
	}

	files := make(map[string][]byte, 6)
	for _, palette := range themes {
		pages := []struct {
			name, template string
			data           any
		}{
			{
				"overview", "card.svg",
				card{
					heading: heading{palette, "overview", "GitHub Overview", "overview",
						"Stars and forks are totals for public, non-fork repositories owned by the account. " +
							"Account totals use data visible to GitHub's API. " +
							describeMetrics(overview) + sourceNote, synthetic},
					Metrics: overview,
				},
			},
			{
				"contributions", "card.svg",
				card{
					heading: heading{palette, "contributions", "Contributions", "contributions",
						"365 complete days, " + period + ". " + describeMetrics(contributions) +
							" Repos committed counts repositories with commit contributions." + sourceNote, synthetic},
					Metrics: contributions,
					Period:  period,
				},
			},
			{
				"activity", "activity.svg",
				activityCard{
					heading: heading{palette, "activity", "Contribution Activity", "activity",
						"365 complete days, " + period + ". " + describeMetrics(activity) +
							" Weekly average is per seven calendar days." + peakDescription + " " +
							graph.Description + sourceNote, synthetic},
					Metrics: activity,
					Chart:   graph,
				},
			},
		}
		for _, page := range pages {
			name := page.name + "-" + palette.Name + ".svg"
			var output bytes.Buffer
			if err := templates.ExecuteTemplate(&output, page.template, page.data); err != nil {
				return nil, fmt.Errorf("render %s: %w", name, err)
			}
			lines := bytes.Split(output.Bytes(), []byte("\n"))
			for i, line := range lines {
				lines[i] = bytes.TrimRight(line, " \t")
			}
			files[name] = bytes.Join(lines, []byte("\n"))
		}
	}
	return files, nil
}

func gridMetrics(specs ...metricSpec) []metric {
	metrics := make([]metric, 0, len(specs))
	for i, spec := range specs {
		x := 20 + (i%3)*124
		rowOffset := (i / 3) * 54
		metrics = append(metrics, newMetric(x, 68+rowOffset, 98+rowOffset, 110,
			spec.Label, spec.Icon, count(spec.Count), 24))
	}
	return metrics
}

func newMetric(x, labelY, valueY, width int, label, icon, value string, fontSize int) metric {
	m := metric{
		X: x, LabelX: x, LabelY: labelY, ValueY: valueY,
		Label: label, Icon: icon, Value: value, FontSize: fontSize,
	}
	if icon != "" {
		m.LabelX += 20
	}
	if value == "" {
		m.Value = "—"
		m.Unavailable = true
		return m
	}

	var units float64
	for _, ch := range value {
		if ch == ',' || ch == '.' {
			units += 0.34
		} else {
			units += 0.64
		}
	}
	maxSize := int(math.Floor(float64(width) / units))
	m.FontSize = min(fontSize, max(15, maxSize))
	if maxSize < 15 {
		m.TextLength = width
	}
	return m
}

func count(value *int64) string {
	if value == nil {
		return ""
	}
	return groupDigits(strconv.FormatInt(*value, 10))
}

func average(value *float64) string {
	if value == nil {
		return ""
	}
	integer, decimal, _ := strings.Cut(strconv.FormatFloat(*value, 'f', 1, 64), ".")
	return groupDigits(integer) + "." + decimal
}

func groupDigits(integer string) string {
	var formatted strings.Builder
	for i, digit := range integer {
		if i > 0 && (len(integer)-i)%3 == 0 {
			formatted.WriteByte(',')
		}
		formatted.WriteRune(digit)
	}
	return formatted.String()
}

func describeMetrics(metrics []metric) string {
	descriptions := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		value := metric.Value
		if metric.Unavailable {
			value = "unavailable"
		}
		descriptions = append(descriptions, metric.Label+": "+value)
	}
	return strings.Join(descriptions, ". ") + "."
}
