package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/gofurry/gofurry/internal/github"
	"github.com/gofurry/gofurry/internal/render"
	"github.com/gofurry/gofurry/internal/stats"
)

const defaultOutput = ".local/profile-preview"

type fixtureData struct {
	End   string       `json:"end"`
	Stats *stats.Input `json:"stats"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], time.Now(), os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "profile-stats:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, now time.Time, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("profile-stats", flag.ContinueOnError)
	flags.SetOutput(stderr)
	username := flags.String("username", "gofurry", "GitHub username")
	output := flags.String("output", defaultOutput, "dedicated output directory for generated files")
	fixture := flags.String("fixture", "", "path to synthetic statistics JSON (offline mode)")
	end := flags.String("end", "", "last complete UTC date, inclusive (YYYY-MM-DD)")
	requireComplete := flags.Bool("require-complete", false, "require complete live statistics and publication-safe SVGs")
	summary := flags.Bool("summary", false, "append live verification results to GITHUB_STEP_SUMMARY")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || strings.TrimSpace(*username) == "" || strings.TrimSpace(*output) == "" {
		return errors.New("supply a username and output directory without positional arguments")
	}
	synthetic := *fixture != ""
	if synthetic && (*requireComplete || *summary) {
		return errors.New("--require-complete and --summary require live GitHub data")
	}
	var summaryPath string
	if *summary {
		summaryPath = os.Getenv("GITHUB_STEP_SUMMARY")
		if summaryPath == "" {
			return errors.New("--summary requires GITHUB_STEP_SUMMARY")
		}
	}
	window := stats.NewWindow(now)
	if *end != "" {
		var err error
		window, err = parseWindow(*end)
		if err != nil {
			return err
		}
	}

	var input stats.Input
	if synthetic {
		data, err := readFixture(*fixture)
		if err != nil {
			return err
		}
		if *end != "" && *end != data.End {
			return errors.New("--end must match the fixture end date")
		}
		window, err = parseWindow(data.End)
		if err != nil {
			return err
		}
		input = *data.Stats
	} else {
		if window.End.After(stats.NewWindow(now).End) {
			return errors.New("--end must be a complete UTC date")
		}
		token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		if token == "" {
			return errors.New("set GITHUB_TOKEN to a public-data credential or supply --fixture")
		}
		var err error
		input, err = github.NewClient(token).Fetch(ctx, *username, window)
		if err != nil {
			return summarizeFailure(summaryPath, window, "GitHub data retrieval did not complete. See the command log for the sanitized error.", err)
		}
	}

	report, err := stats.Build(window, input)
	if err != nil {
		return summarizeFailure(summaryPath, window, "GitHub data was retrieved, but the calendar or metrics could not be processed. See the command log for the sanitized error.", err)
	}
	var verificationErr error
	if *requireComplete || *summary {
		verificationErr = verifyPublicationData(report)
	}
	if *requireComplete && verificationErr != nil {
		if summaryPath != "" {
			return errors.Join(verificationErr, appendJobSummary(summaryPath, publicationSummary(input, report, verificationErr, false)))
		}
		return verificationErr
	}
	files, err := render.All(report, synthetic)
	if err != nil {
		return err
	}
	if *requireComplete {
		if err := validatePublicationSVGs(files); err != nil {
			return summarizeFailure(summaryPath, window, "The data checks passed, but the SVG publication checks failed. See the command log for the sanitized error.", err)
		}
	}
	page, err := previewHTML(*username, synthetic)
	if err != nil {
		return err
	}
	files["index.html"] = page
	if summaryPath != "" {
		if err := appendJobSummary(summaryPath, publicationSummary(input, report, verificationErr, *requireComplete)); err != nil {
			return err
		}
	}
	if err := replaceOutput(ctx, *output, files); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Generated 6 SVGs and index.html in %s\n", *output)
	return nil
}

func parseWindow(end string) (stats.Window, error) {
	date, err := time.Parse(time.DateOnly, end)
	if err != nil || date.Year() < 2 {
		return stats.Window{}, errors.New("invalid end date (expected YYYY-MM-DD)")
	}
	return stats.WindowEnding(date), nil
}

func readFixture(path string) (fixtureData, error) {
	file, err := os.Open(path)
	if err != nil {
		return fixtureData{}, fmt.Errorf("open fixture: %w", err)
	}
	defer file.Close()
	const maxSize = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return fixtureData{}, fmt.Errorf("read fixture: %w", err)
	}
	if len(data) > maxSize {
		return fixtureData{}, errors.New("fixture exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var fixture fixtureData
	if err := decoder.Decode(&fixture); err != nil {
		return fixtureData{}, fmt.Errorf("decode fixture: %w", err)
	}
	if fixture.Stats == nil || decoder.Decode(new(any)) != io.EOF {
		return fixtureData{}, errors.New("fixture must contain a single JSON object with statistics")
	}
	return fixture, nil
}
