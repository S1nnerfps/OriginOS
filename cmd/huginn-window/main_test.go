package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewCommand(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"-theme", "light", "-palette", "amber", "-pause-memory",
		"-prefs", filepath.Join(t.TempDir(), "absent", "sample.json")}, &out, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `<body class="theme-light palette-amber `) {
		t.Fatal("preview did not use the explicit theme and palette")
	}
}
