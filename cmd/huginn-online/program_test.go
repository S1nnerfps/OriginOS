package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
)

func TestProgramChecks(t *testing.T) {
	source := "<!doctype html><html><body>" + strings.Repeat("汉字", 1200) + "</body></html>"
	good := `{"language":"html","complete":true,"source":"` + source + `"}`
	if a := checkProgram([]byte(good), nil); a.Status != "ready" || a.Source != source {
		t.Fatal("source damaged")
	}
	for _, s := range []string{strings.Replace(good, "true", "false", 1), strings.Replace(good, "</body>", "", 1), strings.Replace(good, "</html>", "", 1), `{"language":"../html","source":"bad","complete":true}`} {
		if a := checkProgram([]byte(s), nil); a.Status != "incomplete" || a.Source != "" {
			t.Fatal("invalid artifact")
		}
	}
	if a := checkProgram([]byte(good), deepseek.ErrTruncated); a.Status != "truncated" || a.Source != "" {
		t.Fatal("partial source delivered")
	}
}
func TestProgramBusyAndQuota(t *testing.T) {
	p := sessionProvider{busy: make(chan struct{}, 1)}
	p.busy <- struct{}{}
	r := huginn.CloudRequest{Mode: huginn.Othr, Prompt: "single file html game"}
	b, err := p.Reply(t.Context(), r)
	if err != nil || !strings.Contains(string(b), "still generating") || p.count != 0 {
		t.Fatalf("busy %s %v", b, err)
	}
	p.count = sessionLimit
	if _, err = p.Reply(t.Context(), r); err != huginn.ErrQuota {
		t.Fatal(err)
	}
}

func TestSnippetOriginalBytes(t *testing.T) {
	dir := t.TempDir()
	p := sessionProvider{draftPath: filepath.Join(dir, "window.json"), count: 2}
	for _, s := range []string{"\t中文🚀\\xE4\r\n<&>\\u4e2d", strings.Repeat("中文", 750)} {
		wire, _ := json.Marshal(map[string]any{"code": map[string]string{"language": "html", "source": s}})
		reply, err := p.attachSnippet(wire)
		if err != nil || len(reply) > 4096 || bytes.Equal(wire, reply) != (len(wire) <= 4096) {
			t.Fatal("wrong preview", err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "program-2.json"))
		var a artifact
		if err != nil || json.Unmarshal(data, &a) != nil || a.Source != s || a.Language != "text" {
			t.Fatal("source changed")
		}
	}
}
