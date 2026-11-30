package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofurry/gofurry/internal/render"
	"github.com/gofurry/gofurry/internal/stats"
)

func TestFixturePreviewAndFailureProtection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	output := filepath.Join(root, "preview")
	fixture := filepath.Join("..", "..", "testdata", "profile-synthetic.json")
	args := []string{"--fixture", fixture, "--output", output}
	t.Setenv("GITHUB_TOKEN", "unused-in-fixture-mode")
	if err := run(ctx, args, time.Time{}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	first := readOutput(t, output)
	for _, name := range outputNames[:6] {
		if !bytes.Contains(first["index.html"], []byte(`src="`+name+`"`)) {
			t.Errorf("preview has no reference to %s", name)
		}
	}
	if !bytes.Contains(first["index.html"], []byte("合成测试数据")) {
		t.Error("preview lacks the sample data notice")
	}
	if err := run(ctx, args, time.Now(), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertOutput(t, output, first)

	broken := filepath.Join(root, "broken.json")
	if err := os.WriteFile(broken, []byte(`{"end":"2026-11-30", "stats":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"--fixture", broken, "--output", output}, time.Now(), io.Discard, io.Discard); err == nil {
		t.Fatal("invalid fixture was accepted")
	}
	assertOutput(t, output, first)

	generated := readOutput(t, output)
	generated["activity-dark.svg"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg"><title/><desc/><g></svg>`)
	if err := replaceOutput(ctx, output, generated); err == nil {
		t.Fatal("invalid staged SVG was accepted")
	}
	assertOutput(t, output, first)

	if err := os.WriteFile(filepath.Join(output, "other.svg"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := replaceOutput(ctx, output, first); err == nil {
		t.Fatal("output with an unmanaged file was accepted")
	}
	data, err := os.ReadFile(filepath.Join(output, "other.svg"))
	if err != nil || string(data) != "keep" {
		t.Fatalf("unmanaged file was changed: %q, %v", data, err)
	}
	assertOutput(t, output, first)
}

func TestOutputRollback(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "preview")
	backup := filepath.Join(root, "previous")
	if err := os.Mkdir(output, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(output, "index.html")
	if err := os.WriteFile(old, []byte("previous preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	keep, err := installOutput(output, filepath.Join(root, "missing"), backup, true)
	if keep || err == nil {
		t.Fatalf("rollback result = (%t, %v)", keep, err)
	}
	data, err := os.ReadFile(old)
	if err != nil || string(data) != "previous preview" {
		t.Fatalf("previous output not restored: %q, %v", data, err)
	}
}

func TestLiveModeRequiresCredential(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	err := run(context.Background(), nil, time.Now(), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPublicationRequiresLiveData(t *testing.T) {
	for _, flag := range []string{"--require-complete", "--summary"} {
		err := run(context.Background(), []string{flag, "--fixture", "fixture.json"}, time.Now(), io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "require live GitHub data") {
			t.Fatalf("unexpected %s result: %v", flag, err)
		}
	}
}

func TestPublicationVerificationSummary(t *testing.T) {
	fixture, err := readFixture(filepath.Join("..", "..", "testdata", "profile-synthetic.json"))
	if err != nil {
		t.Fatal(err)
	}
	window, err := parseWindow(fixture.End)
	if err != nil {
		t.Fatal(err)
	}
	input := *fixture.Stats
	zero := int64(0)
	input.Forks = &zero
	input.RestrictedContributions = &zero
	report, err := stats.Build(window, input)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPublicationData(report); err != nil {
		t.Fatal(err)
	}
	for _, synthetic := range []bool{false, true} {
		files, err := render.All(report, synthetic)
		if err != nil {
			t.Fatal(err)
		}
		if err := validatePublicationSVGs(files); (err != nil) != synthetic {
			t.Fatalf("unexpected SVG validation for synthetic=%t: %v", synthetic, err)
		}
	}
	complete := publicationSummary(input, report, nil, true)
	for _, phrase := range []string{
		"365 / 365 known UTC days", "52 / 52 full weeks", "All six SVGs passed", "Data completeness checks passed",
		"API-reported restricted contributions: 0", "| Overview · Forks received | 0 |", "| Activity · Peak week |",
	} {
		if !strings.Contains(complete, phrase) {
			t.Errorf("complete summary is missing %q", phrase)
		}
	}

	input.Forks = nil
	input.Days = input.Days[1:]
	report, err = stats.Build(window, input)
	if err != nil {
		t.Fatal(err)
	}
	err = verifyPublicationData(report)
	if err == nil || !strings.Contains(err.Error(), "calendar verification: missing days") {
		t.Fatalf("incomplete data passed publication verification: %v", err)
	}
	incomplete := publicationSummary(input, report, err, false)
	for _, phrase := range []string{
		"364 / 365 known UTC days", "publication verification failed", "| Overview · Forks received | Unavailable |",
	} {
		if !strings.Contains(incomplete, phrase) {
			t.Errorf("incomplete summary is missing %q", phrase)
		}
	}
	if strings.Contains(incomplete, "All six SVGs passed") {
		t.Error("incomplete summary claims the SVGs were checked")
	}
}

func readOutput(t *testing.T, path string) map[string][]byte {
	t.Helper()
	result := make(map[string][]byte, len(outputNames))
	for _, name := range outputNames {
		data, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			t.Fatal(err)
		}
		result[name] = data
	}
	return result
}

func assertOutput(t *testing.T, path string, expected map[string][]byte) {
	t.Helper()
	for name, data := range readOutput(t, path) {
		if !bytes.Equal(data, expected[name]) {
			t.Errorf("generated bytes changed for %s", name)
		}
	}
}
