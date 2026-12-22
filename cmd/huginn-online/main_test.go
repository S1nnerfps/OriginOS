package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"originos/internal/huginn"
)

func TestGeneratedDraftReferences(t *testing.T) {
	p := sessionProvider{draftPath: filepath.Join(t.TempDir(), "window.json"), count: 1}
	request := huginn.CloudRequest{Mode: huginn.Othr, Prompt: "Create a temperature converter window"}
	model := []byte(`{"generated_window":{"title":"Temperature Converter","inputs":[{"id":"c","label":"°C","default":"0"}],"actions":[{"label":"Convert","formula":"c*9/5+32"}]}}`)
	first, err := p.recordReply(request, model)
	if err != nil || string(first) != `{"web_window":"Temperature Converter"}` {
		t.Fatalf("generated reply = %s, %v", first, err)
	}
	if err := p.renameWindow("My Converter"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p.draftPath)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := p.recordReply(huginn.CloudRequest{Mode: huginn.Othr, Prompt: "where is it?"}, []byte(`{"reuse_window":true}`))
	if err != nil || !strings.Contains(string(reply), "My Converter") {
		t.Fatalf("reference reply = %s, %v", reply, err)
	}
	after, err := os.ReadFile(p.draftPath)
	if err != nil || string(after) != string(before) || len(p.recent) != 2 || p.window.Revision != 1 {
		t.Fatalf("reference changed the window: %s, %v", after, err)
	}
	invalid := []byte(`{"generated_window":{"title":"Demo","inputs":[],"actions":[],"script":"open('file')"}}`)
	reply, err = p.recordReply(request, invalid)
	if err != nil || !p.draftError || !strings.Contains(string(reply), "renderer") || p.window.Title != "My Converter" {
		t.Fatalf("bad-draft reply = %s, %v", reply, err)
	}
}
