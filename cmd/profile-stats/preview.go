package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
)

//go:embed preview.html
var previewSource string

var previewTemplate = template.Must(template.New("preview").Parse(previewSource))

func previewHTML(username string, synthetic bool) ([]byte, error) {
	data := struct {
		Username  string
		Synthetic bool
	}{username, synthetic}
	var page bytes.Buffer
	if err := previewTemplate.Execute(&page, data); err != nil {
		return nil, fmt.Errorf("render preview page: %w", err)
	}
	return page.Bytes(), nil
}
