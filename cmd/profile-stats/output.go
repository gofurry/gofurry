package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var outputNames = []string{
	"overview-light.svg", "overview-dark.svg", "contributions-light.svg", "contributions-dark.svg",
	"activity-light.svg", "activity-dark.svg", "index.html",
}

func validatePublicationSVGs(files map[string][]byte) error {
	for _, name := range outputNames[:len(outputNames)-1] {
		data := files[name]
		if bytes.Contains(bytes.ToLower(data), []byte("sample data")) {
			return fmt.Errorf("%s contains a sample data marker", name)
		}
		if err := validateSVG(data); err != nil {
			return fmt.Errorf("validate %s: %w", name, err)
		}
		if err := validateStaticSVG(data); err != nil {
			return fmt.Errorf("validate %s: %w", name, err)
		}
	}
	return nil
}

func validateStaticSVG(data []byte) error {
	const namespace = "http://www.w3.org/2000/svg"
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch item := token.(type) {
		case xml.Directive, xml.ProcInst:
			return errors.New("unexpected SVG directive or processing instruction")
		case xml.StartElement:
			if item.Name.Space != namespace {
				return errors.New("unexpected SVG element namespace")
			}
			switch item.Name.Local {
			case "svg", "title", "desc", "defs", "linearGradient", "stop", "rect", "g", "text", "path", "circle":
			default:
				return errors.New("unexpected SVG element")
			}
			for _, attr := range item.Attr {
				name := strings.ToLower(attr.Name.Local)
				if attr.Name.Space != "" || name == "href" || name == "src" || strings.HasPrefix(name, "on") ||
					(name == "style" && attr.Value != "font-variant-numeric: tabular-nums") {
					return errors.New("unexpected SVG resource or scripting attribute")
				}
				if strings.Contains(strings.ToLower(attr.Value), "url(") &&
					attr.Value != "url(#activity-line)" && attr.Value != "url(#activity-area)" {
					return errors.New("unexpected SVG URL reference")
				}
			}
		}
	}
}

func replaceOutput(ctx context.Context, path string, files map[string][]byte) error {
	if len(files) != len(outputNames) {
		return errors.New("incomplete set of generated files")
	}
	output, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	parent := filepath.Dir(output)
	if output == parent {
		return errors.New("output must be a dedicated directory")
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create output parent: %w", err)
	}
	transaction, err := os.MkdirTemp(parent, ".profile-stats-")
	if err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(transaction)
		}
	}()
	next := filepath.Join(transaction, "next")
	if err := os.Mkdir(next, 0o755); err != nil {
		return err
	}
	for _, name := range outputNames {
		data, ok := files[name]
		if !ok || len(data) == 0 {
			return fmt.Errorf("missing generated file %s", name)
		}
		staged := filepath.Join(next, name)
		if err := os.WriteFile(staged, data, 0o644); err != nil {
			return fmt.Errorf("stage %s: %w", name, err)
		}
		if err := validateStaged(staged, name); err != nil {
			return fmt.Errorf("validate %s: %w", name, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	lock := filepath.Join(parent, "."+filepath.Base(output)+".lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		return fmt.Errorf("lock output directory: %w", err)
	}
	defer os.Remove(lock)
	exists, err := checkOutput(output)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	keepBackup, err = installOutput(output, next, filepath.Join(transaction, "previous"), exists)
	return err
}

func validateStaged(path, name string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if name != "index.html" {
		return validateSVG(data)
	}
	if !bytes.HasPrefix(data, []byte("<!doctype html>")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("</html>")) {
		return errors.New("missing preview document boundaries")
	}
	for _, svg := range outputNames[:len(outputNames)-1] {
		if bytes.Count(data, []byte(`src="`+svg+`"`)) != 1 {
			return fmt.Errorf("expected one preview image for %s", svg)
		}
	}
	return nil
}

func checkOutput(output string) (bool, error) {
	info, err := os.Lstat(output)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, errors.New("output must be a dedicated directory")
	}
	entries, err := os.ReadDir(output)
	if err != nil {
		return false, err
	}
	allowed := make(map[string]bool, len(outputNames))
	for _, name := range outputNames {
		allowed[name] = true
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] || !entry.Type().IsRegular() {
			return false, fmt.Errorf("output contains an unmanaged entry %q", entry.Name())
		}
	}
	return true, nil
}

// installOutput keeps the backup when restoration itself fails.
func installOutput(output, next, backup string, exists bool) (bool, error) {
	if exists {
		if err := os.Rename(output, backup); err != nil {
			return false, fmt.Errorf("save previous output: %w", err)
		}
	}
	if err := os.Rename(next, output); err != nil {
		if exists {
			if restoreErr := os.Rename(backup, output); restoreErr != nil {
				return true, fmt.Errorf("install output: %w; restore failed: %w; previous output is at %s", err, restoreErr, backup)
			}
		}
		return false, fmt.Errorf("install output: %w", err)
	}
	return false, nil
}

func validateSVG(data []byte) error {
	const namespace = "http://www.w3.org/2000/svg"
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var depth int
	var root, title, desc bool
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch item := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if root || item.Name != (xml.Name{Space: namespace, Local: "svg"}) {
					return errors.New("expected one SVG root")
				}
				root = true
			}
			if depth == 1 && item.Name.Space == namespace {
				title = title || item.Name.Local == "title"
				desc = desc || item.Name.Local == "desc"
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(item)) > 0 {
				return errors.New("unexpected data outside SVG root")
			}
		}
	}
	if !root || !title || !desc {
		return errors.New("SVG must contain title and desc")
	}
	return nil
}
