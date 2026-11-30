package main

import (
	"testing"
	"time"

	"github.com/gofurry/gofurry/internal/render"
	"github.com/gofurry/gofurry/internal/stats"
)

func TestPublicationSVGChecks(t *testing.T) {
	report, err := stats.Build(stats.WindowEnding(time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)), stats.Input{})
	if err != nil {
		t.Fatal(err)
	}
	live, err := render.All(report, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := validatePublicationSVGs(live); err != nil {
		t.Fatal(err)
	}
	const open = `<svg xmlns="http://www.w3.org/2000/svg"><title>Chart</title><desc>Chart description</desc>`
	for _, body := range []string{
		`<text>Sample data</text>`, `<script/>`, `<image href="https://example.com/image.svg"/>`,
		`<g onclick="alert(1)"/>`, `<g fill="url(https://example.com/asset.svg)"/>`,
		`<g style="font-family: external"/>`, `<?xml-stylesheet href="https://example.com/style.css"?>`,
	} {
		live["activity-dark.svg"] = []byte(open + body + `</svg>`)
		if err := validatePublicationSVGs(live); err == nil {
			t.Errorf("publication accepted %s", body)
		}
	}
	delete(live, "activity-dark.svg")
	if err := validatePublicationSVGs(live); err == nil {
		t.Fatal("publication accepted an incomplete output set")
	}
}
