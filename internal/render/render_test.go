package render

import (
	"bytes"
	"encoding/xml"
	"math"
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
		for _, card := range []struct{ name, title, viewBox string }{
			{"overview", "GitHub Overview", "0 0 392 180"},
			{"contributions", "Contributions", "0 0 392 180"},
			{"activity", "Contribution Activity", "0 0 800 280"},
		} {
			name := card.name + "-" + palette.Name + ".svg"
			t.Run(name, func(t *testing.T) {
				doc := first[name]
				if len(doc) == 0 || !bytes.Equal(doc, second[name]) {
					t.Fatal("missing or nondeterministic SVG")
				}
				tree := readSVG(t, doc)
				if tree.Role != "img" || tree.ViewBox != card.viewBox || tree.Title.Text != card.title ||
					tree.LabelledBy != tree.Title.ID+" "+tree.Description.ID {
					t.Errorf("unexpected accessibility metadata or dimensions: %+v", tree)
				}
				if tree.Border.Width != "2" || tree.Border.Color != palette.Border {
					t.Errorf("unexpected card border: %+v", tree.Border)
				}
				for _, color := range []string{palette.Background, palette.Border, palette.Text, palette.Muted, palette.Accent} {
					if !bytes.Contains(doc, []byte(color)) {
						t.Errorf("missing %s color %s", palette.Name, color)
					}
				}
				if !strings.Contains(tree.Description.Text, "Sample data") || !bytes.Contains(doc, []byte(">Sample data</text>")) {
					t.Error("SVG fixture label is not exposed both visually and in the description")
				}
				if card.name == "contributions" {
					period := window.Start.Format(time.DateOnly) + " – " + window.End.Format(time.DateOnly) + " UTC"
					found := false
					for _, text := range tree.Texts {
						if text.Text == period && text.X == "372" && text.Y == "33" && text.Anchor == "end" {
							found = true
						}
					}
					if !found {
						t.Error("statistical period is missing from the top-right corner")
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

	unavailable, err := stats.Build(window, stats.Input{})
	if err != nil {
		t.Fatal(err)
	}
	files, err := All(unavailable, true)
	if err != nil {
		t.Fatal(err)
	}
	doc := files["activity-light.svg"]
	if !bytes.Contains(doc, []byte("No activity data available")) || bytes.Contains(doc, []byte(`>0</text>`)) {
		t.Error("unavailable activity must have a visible status and no fabricated zeros")
	}
}

func TestLargePeaksHaveFiniteScaleAndDistinctLabels(t *testing.T) {
	for _, peak := range []int64{1, 9, 37, 310, 7_588, 1_234_000_000, 2e18, math.MaxInt64} {
		step, intervals := chartScale(peak)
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
	Role        string    `xml:"role,attr"`
	ViewBox     string    `xml:"viewBox,attr"`
	LabelledBy  string    `xml:"aria-labelledby,attr"`
	Title       namedText `xml:"title"`
	Description namedText `xml:"desc"`
	Border      struct {
		Width string `xml:"stroke-width,attr"`
		Color string `xml:"stroke,attr"`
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
