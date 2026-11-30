package render

import (
	"bytes"
	"encoding/xml"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofurry/gofurry/internal/stats"
)

func TestAllThemesAndCardsAreDeterministicSVG(t *testing.T) {
	window := stats.WindowEnding(time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC))
	report := buildReport(t, window, nil, map[int]*int64{0: amount(7), 35: amount(124)})
	first, err := All(report, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := All(report, true)
	if err != nil {
		t.Fatal(err)
	}

	if len(first) != 6 || len(second) != 6 {
		t.Fatalf("expected six files after each render, got %d and %d", len(first), len(second))
	}
	for _, palette := range themes {
		for _, card := range []struct {
			name, title, viewBox, period string
			labels                       []string
		}{
			{"overview", "GitHub Overview", "0 0 392 168", "",
				[]string{"Stars earned", "Forks received", "Followers", "Public repos", "Pull requests", "Issues"}},
			{"contributions", "Contributions", "0 0 392 168",
				window.Start.Format(time.DateOnly) + " – " + window.End.Format(time.DateOnly) + " UTC",
				[]string{"Commits", "Pull requests", "Code reviews", "Repos committed", "Issues opened", "Repos created"}},
			{"activity", "Contribution Activity", "0 0 800 300", "",
				[]string{"Total contributions", "Active days", "Weekly average", "Peak week"}},
		} {
			name := card.name + "-" + palette.Name + ".svg"
			t.Run(name, func(t *testing.T) {
				doc := first[name]
				if len(doc) == 0 || !bytes.Equal(doc, second[name]) {
					t.Fatal("missing or nondeterministic SVG")
				}
				for _, line := range bytes.Split(doc, []byte("\n")) {
					if !bytes.Equal(line, bytes.TrimRight(line, " \t")) {
						t.Fatal("SVG has trailing whitespace that would fail the publication diff check")
					}
				}
				tree := readSVG(t, doc)
				if tree.Role != "img" || tree.ViewBox != card.viewBox || tree.Title.Text != card.title ||
					tree.LabelledBy != tree.Title.ID+" "+tree.Description.ID {
					t.Errorf("unexpected accessibility metadata or dimensions: %+v", tree)
				}
				if tree.Border.Width != "2" || tree.Border.Radius != "8" || tree.Border.Color != palette.Border {
					t.Errorf("unexpected card border: %+v", tree.Border)
				}
				colors := []string{palette.Background, palette.Border, palette.Text, palette.Muted, palette.HeadingIcon}
				if card.name == "activity" {
					colors = append(colors, palette.ChartLeft, palette.ChartMiddle, palette.ChartRight,
						palette.Area, palette.Peak, palette.Average, palette.Grid)
				} else {
					colors = append(colors, palette.MetricIcon)
				}
				for _, color := range colors {
					if !bytes.Contains(doc, []byte(color)) {
						t.Errorf("missing %s color %s", palette.Name, color)
					}
				}
				if !strings.Contains(tree.Description.Text, "Sample data") || !bytes.Contains(doc, []byte(">Sample data</text>")) {
					t.Error("SVG fixture label is not exposed both visually and in the description")
				}
				var labels []string
				periodFound := false
				for _, text := range tree.Texts {
					if slices.Contains(card.labels, text.Text) {
						labels = append(labels, text.Text)
					}
					if card.period != "" && text.Text == card.period {
						periodFound = true
						if text.X != "372" || text.Y != "33" || text.Anchor != "end" {
							t.Errorf("date range should be aligned to the top right: %+v", text)
						}
					}
				}
				if !slices.Equal(labels, card.labels) {
					t.Errorf("metric labels in order = %v, want %v", labels, card.labels)
				}
				if card.period != "" && !periodFound {
					t.Error("date range is missing")
				}
				if card.name != "activity" {
					textCount := 2 + 2*len(card.labels)
					if card.period != "" {
						textCount++
					}
					if len(tree.Texts) != textCount || len(tree.Paths) != 0 {
						t.Error("compact card contains extra text or a divider")
					}
				}
				if !bytes.Contains(doc, []byte("font-variant-numeric: tabular-nums")) {
					t.Error("missing tabular numerals")
				}
				if card.name == "activity" {
					for _, id := range []string{"activity-line", "activity-area"} {
						if !bytes.Contains(doc, []byte(`id="`+id+`"`)) {
							t.Errorf("missing %s gradient", id)
						}
					}
					lineColors := [3]string{"#1A7F37", "#1A7F37", "#1A7F37"}
					if palette.Name == "dark" {
						lineColors = [3]string{"#FBBF24", "#F59E0B", "#FB923C"}
					}
					for i, offset := range []string{"0%", "55%", "100%"} {
						if !bytes.Contains(doc, []byte(`<stop offset="`+offset+`" stop-color="`+lineColors[i]+`"/>`)) {
							t.Errorf("wrong %s chart stroke at %s, want %s", palette.Name, offset, lineColors[i])
						}
					}
				}
			})
		}
	}
}

func TestOverviewDistinguishesZeroFromUnavailable(t *testing.T) {
	window := stats.WindowEnding(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	report := buildReport(t, window, nil, nil)
	report.Stars = amount(math.MaxInt64)
	report.PullRequests = amount(0)
	files, err := All(report, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["overview-light.svg"]
	parsed := readSVG(t, doc)
	for _, phrase := range []string{"Stars earned: 9,223,372,036,854,775,807", "Pull requests: 0", "Issues: unavailable"} {
		if !strings.Contains(parsed.Description.Text, phrase) {
			t.Errorf("accessible description lacks %q: %s", phrase, parsed.Description.Text)
		}
	}
	for _, text := range []string{`textLength="110"`, `>0</text>`, `aria-label="Unavailable">—</text>`} {
		if !bytes.Contains(doc, []byte(text)) {
			t.Errorf("missing visual value %q", text)
		}
	}
	if bytes.Contains(doc, []byte("Sample data")) {
		t.Error("live rendering has a fixture label")
	}
	if bytes.Contains(doc, []byte("Public repository stars · Visible account totals")) {
		t.Error("Overview still has a visible footer")
	}
}

func TestActivityRendersKnownZerosAtBaseline(t *testing.T) {
	window := stats.WindowEnding(time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC))
	report := buildReport(t, window, amount(0), nil)
	graph := newChart(report)
	if len(graph.Ticks) != 2 || graph.Ticks[0].Label != "0" || graph.Ticks[1].Label != "1" {
		t.Errorf("unexpected zero scale: %+v", graph.Ticks)
	}
	if graph.Partial == nil || graph.Partial.X != coordinate(chartLeft) || graph.Partial.Y != coordinate(chartBottom) {
		t.Errorf("zero partial bucket must be separate at the baseline, got %+v", graph.Partial)
	}
	if graph.Peak == nil || graph.Peak.Value != "0" || graph.Peak.Point.X != coordinate(chartRight) ||
		graph.Peak.Point.Y != coordinate(chartBottom) || graph.Peak.Anchor != "end" {
		t.Errorf("known zero peak must mark the latest full week with an inward label, got %+v", graph.Peak)
	}
	if graph.AverageY != coordinate(chartBottom) {
		t.Errorf("known zero average should lie on the baseline, got %s", graph.AverageY)
	}
	if len(graph.Segments) != 1 || strings.Count(graph.Segments[0].Line, " L ") != 51 ||
		!strings.HasSuffix(graph.Segments[0].Line, coordinate(chartRight)+" "+coordinate(chartBottom)) {
		t.Errorf("expected a straight baseline for 52 full weeks, got %+v", graph.Segments)
	}
	files, err := All(report, true)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["activity-dark.svg"]
	for _, text := range []string{">0.0</text>", ">Feb</text>", "first bucket covers 1 day", "(partial bucket)", `fill="url(#activity-area)"`} {
		if !bytes.Contains(doc, []byte(text)) {
			t.Errorf("missing zero plot feature %q", text)
		}
	}
	if graph.Note != "" || bytes.Contains(doc, []byte("Contributions per 7 days")) {
		t.Error("complete activity data still has a visible footer")
	}
}

func TestActivityDoesNotBridgeMissingWeeks(t *testing.T) {
	window := stats.WindowEnding(time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC))
	report := buildReport(t, window, nil, map[int]*int64{0: amount(8), 22: nil, 160: amount(310)})
	graph := newChart(report)
	if graph.Partial == nil || len(graph.Segments) != 2 || !strings.Contains(graph.Note, "missing dates") {
		t.Fatalf("missing date must split the plot and keep the leading partial bucket: %+v", graph)
	}
	if strings.Contains(graph.Segments[0].Line, " C ") || strings.Contains(graph.Segments[1].Line, " C ") {
		t.Error("contribution lines must have straight segments")
	}
	files, err := All(report, true)
	if err != nil {
		t.Fatal(err)
	}
	if doc := files["activity-light.svg"]; bytes.Contains(doc, []byte(`stroke-dasharray="4 4"`)) ||
		bytes.Count(doc, []byte(">Weekly average</text>")) != 1 || bytes.Contains(doc, []byte("<title>Peak week:")) {
		t.Error("unavailable averages and peak must omit reference lines, legends and markers")
	}

	unavailable, err := stats.Build(window, stats.Input{})
	if err != nil {
		t.Fatal(err)
	}
	files, err = All(unavailable, true)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["activity-light.svg"]
	if !bytes.Contains(doc, []byte("No activity data available")) || bytes.Contains(doc, []byte(`>0</text>`)) {
		t.Error("unavailable activity must have a visible status and no fabricated zeros")
	}
}

func TestActivityPlotsExactAverageAndPeak(t *testing.T) {
	window := stats.WindowEnding(time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC))
	report := buildReport(t, window, amount(12), map[int]*int64{1: amount(4), 10: amount(4), 364: amount(4)})
	graph := newChart(report)
	if graph.AverageY != "231.52" {
		t.Errorf("average y = %s, want 231.52 based on the unrounded weekly average", graph.AverageY)
	}
	if graph.Peak == nil || graph.Peak.Value != "4" || graph.Peak.Point.Y != coordinate(chartTop) || graph.Peak.ValueY != "100.00" {
		t.Errorf("peak week needs an inline annotation with room above the chart, got %+v", graph.Peak)
	}
	files, err := All(report, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["activity-light.svg"]
	for _, fragment := range []string{`d="M 66 231.52 H 779"`, `stroke-dasharray="4 4"`, ">Weekly contributions</text>",
		"Weekly average: 0.2", "Peak week spans 2025-01-04 – 2025-01-10 UTC", "Peak week: 2025-01-04 – 2025-01-10 UTC: 4 contributions"} {
		if !bytes.Contains(doc, []byte(fragment)) {
			t.Errorf("rendered activity is missing %q", fragment)
		}
	}
	if bytes.Count(doc, []byte(">Weekly average</text>")) != 2 {
		t.Error("known average must appear in both summary and legend")
	}
}

func TestActivityWithOnlyPartialDataOmitsWeeklyLegend(t *testing.T) {
	window := stats.WindowEnding(time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC))
	report, err := stats.Build(window, stats.Input{
		Days: []stats.Day{{Date: window.Start.Format(time.DateOnly), Count: amount(5)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := All(report, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["activity-light.svg"]
	if !bytes.Contains(doc, []byte("5 contributions (partial bucket)")) ||
		bytes.Contains(doc, []byte(">Weekly contributions</text>")) ||
		bytes.Contains(doc, []byte(`stroke-dasharray="4 4"`)) {
		t.Error("an isolated first-day count should not display a weekly-data legend")
	}
}

func TestActivityScaleIncludesAverageBeyondBucketMaximum(t *testing.T) {
	window := stats.WindowEnding(time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC))
	counts := make(map[int]*int64)
	for day := 0; day < 365; day += 7 {
		counts[day] = amount(1)
	}
	report := buildReport(t, window, amount(53), counts)
	graph := newChart(report)
	if got := graph.Ticks[len(graph.Ticks)-1].Label; got != "2" {
		t.Errorf("upper axis tick = %s, want 2 to fit the average of the 53 plotted buckets", got)
	}
}

func TestLargePeaksHaveFiniteScaleAndDistinctLabels(t *testing.T) {
	for _, peak := range []int64{1, 9, 37, 310, 7_588, 1_234_000_000, 2e18, math.MaxInt64} {
		step, intervals := chartScale(float64(peak))
		maximum := step * float64(intervals)
		if maximum < float64(peak) || math.IsNaN(maximum) || math.IsInf(maximum, 0) || intervals < 1 || intervals > 4 {
			t.Errorf("scale for %d does not cover peak: %f × %d", peak, step, intervals)
		}
		labels := make(map[string]bool, intervals+1)
		for i := 0; i <= intervals; i++ {
			label := tickLabel(float64(i) * step)
			if labels[label] {
				t.Errorf("scale for %d has duplicate label %q", peak, label)
			}
			labels[label] = true
		}
	}
}

func TestEmbeddedSVGTemplateEscapesText(t *testing.T) {
	label := `GitHub <user> & "friend" 'profile'`
	data := card{heading: heading{Theme: themes[0], ID: "escaping", Title: label, Description: label}}
	var output bytes.Buffer
	if err := templates.ExecuteTemplate(&output, "card.svg", data); err != nil {
		t.Fatal(err)
	}
	doc := readSVG(t, output.Bytes())
	if doc.Title.Text != label || doc.Description.Text != label {
		t.Errorf("escaped text failed SVG round-trip: title %q, desc %q", doc.Title.Text, doc.Description.Text)
	}
}

type namedText struct {
	ID   string `xml:"id,attr"`
	Text string `xml:",chardata"`
}

type structuralSVG struct {
	XMLName     xml.Name
	Role        string     `xml:"role,attr"`
	ViewBox     string     `xml:"viewBox,attr"`
	LabelledBy  string     `xml:"aria-labelledby,attr"`
	Title       namedText  `xml:"title"`
	Description namedText  `xml:"desc"`
	Paths       []struct{} `xml:"path"`
	Border      struct {
		Width  string `xml:"stroke-width,attr"`
		Color  string `xml:"stroke,attr"`
		Radius string `xml:"rx,attr"`
	} `xml:"rect"`
	Texts []struct {
		Text   string `xml:",chardata"`
		X      string `xml:"x,attr"`
		Y      string `xml:"y,attr"`
		Anchor string `xml:"text-anchor,attr"`
	} `xml:"text"`
}

func readSVG(t *testing.T, data []byte) structuralSVG {
	t.Helper()
	var parsed structuralSVG
	if err := xml.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.XMLName != (xml.Name{Space: "http://www.w3.org/2000/svg", Local: "svg"}) {
		t.Fatalf("invalid SVG namespace or root: %v", parsed.XMLName)
	}
	return parsed
}

func amount(n int64) *int64 { return &n }

func buildReport(t *testing.T, window stats.Window, total *int64, counts map[int]*int64) stats.Report {
	t.Helper()
	days := make([]stats.Day, 365)
	zero := amount(0)
	for i := range days {
		count, found := counts[i]
		if !found {
			count = zero
		}
		days[i] = stats.Day{Date: window.Start.AddDate(0, 0, i).Format(time.DateOnly), Count: count}
	}
	report, err := stats.Build(window, stats.Input{Days: days, CalendarTotal: total})
	if err != nil {
		t.Fatal(err)
	}
	return report
}
