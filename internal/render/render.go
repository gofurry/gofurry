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
	Name, Background, Border, Text, Muted, Accent string
}

var themes = [...]theme{
	{"light", "#FFFFFF", "#D0D7DE", "#1F2328", "#656D76", "#1A7F37"},
	{"dark", "#0D1117", "#30363D", "#E6EDF3", "#7D8590", "#56D364"},
}

type metric struct {
	X           int
	LabelX      int
	Label       string
	Icon        string
	Value       string
	FontSize    int
	TextLength  int
	Unavailable bool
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
	overview := []metric{
		newMetric(20, 110, "Stars earned", "star", count(report.Stars), 27),
		newMetric(144, 110, "Pull requests", "pull", count(report.PullRequests), 27),
		newMetric(268, 110, "Issues", "issue", count(report.Issues), 27),
	}
	contributions := []metric{
		newMetric(20, 110, "Commits", "commit", count(report.Commits), 27),
		newMetric(144, 110, "Repositories", "repo", count(report.Repositories), 27),
		newMetric(268, 110, "Code reviews", "review", count(report.CodeReviews), 27),
	}
	activity := []metric{
		newMetric(20, 208, "Total contributions", "", count(report.Activity.Total), 22),
		newMetric(282, 208, "Active days", "", count(report.Activity.ActiveDays), 22),
		newMetric(544, 208, "Weekly average", "", average(report.Activity.WeeklyAverage), 22),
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
						"Public non-fork repository stars and account totals visible to GitHub's API. " +
							describeMetrics(overview) + sourceNote, synthetic},
					Metrics: overview,
				},
			},
			{
				"contributions", "card.svg",
				card{
					heading: heading{palette, "contributions", "Contributions", "contributions",
						"365 complete days, " + period + ". " + describeMetrics(contributions) +
							" Repositories counts repositories with commit contributions." + sourceNote, synthetic},
					Metrics: contributions,
					Period:  period,
				},
			},
			{
				"activity", "activity.svg",
				activityCard{
					heading: heading{palette, "activity", "Contribution Activity", "activity",
						"365 complete days, " + period + ". " + describeMetrics(activity) +
							" Weekly average is per seven calendar days. " + graph.Description + sourceNote, synthetic},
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
			files[name] = output.Bytes()
		}
	}
	return files, nil
}

func newMetric(x, width int, label, icon, value string, fontSize int) metric {
	m := metric{X: x, LabelX: x, Label: label, Icon: icon, Value: value, FontSize: fontSize}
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
