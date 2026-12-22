package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"originos/internal/huginn"
)

const angleForm = `{"generated_window":{"title":"Clock","inputs":[{"id":"h","label":"Hour","default":"0"}],"actions":[{"label":"Hour angle","formula":"h*30"}]}}`

func TestClockRequiresRecentEvidenceForThisRevision(t *testing.T) {
	p := sessionProvider{draftPath: filepath.Join(t.TempDir(), "window.json"), offline: true}
	ask := func(prompt, want string) {
		t.Helper()
		reply, err := p.Reply(t.Context(), huginn.CloudRequest{Mode: huginn.Othr, Prompt: prompt})
		if err != nil || !strings.Contains(string(reply), want) {
			t.Errorf("%q: want %q, got %s, %v", prompt, want, reply, err)
		}
	}
	ask("a local clock", "web_window")
	ask("is it running?", "not confirmed")
	if err := os.WriteFile(p.draftPath+".tick", []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	ask("is it running?", "reported consecutive ticks")
	ask("show a memory monitor window", "no live")
	ask("is the memory monitor running?", "no live")
	if err := p.renameWindow("Desk"); err != nil {
		t.Fatal(err)
	}
	ask("is it running?", "reported consecutive ticks")
	ask("a digital clock", "web_window")
	ask("is it running?", "not confirmed")
	if err := os.WriteFile(p.draftPath+".tick", []byte("2"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{10 * time.Second, -10 * time.Second} {
		when := time.Now().Add(-age)
		if err := os.Chtimes(p.draftPath+".tick", when, when); err != nil {
			t.Fatal(err)
		}
		ask("is it running?", "not confirmed")
	}
}

func TestClockIsLocalAndIndependentOfModelQuota(t *testing.T) {
	p := sessionProvider{draftPath: filepath.Join(t.TempDir(), "window.json"), count: sessionLimit}
	ask := func(prompt string) string {
		reply, err := p.Reply(t.Context(), huginn.CloudRequest{Mode: huginn.Othr, Prompt: prompt})
		if err != nil || p.count != sessionLimit {
			t.Fatalf("local request %q used provider: %v", prompt, err)
		}
		return string(reply)
	}
	if got := ask("Explicit window style: theme=light; draw a dynamic clock window"); !strings.Contains(got, "web_window") ||
		p.window.Clock == nil || p.window.Theme != "light" || p.window.Revision != 1 {
		t.Fatal(got)
	}
	if err := p.renameWindow("Desk"); err != nil {
		t.Fatal(err)
	}
	if got := ask("show a CPU monitor with live data"); !strings.Contains(got, "no live") || p.window.Title != "Desk" {
		t.Fatal(got)
	}
	if got := ask("is it updating in real time?"); !strings.Contains(got, "Desk") || !strings.Contains(got, "browser local time") {
		t.Fatal(got)
	}
	p.offline = true
	if got := ask("draft a calculator window"); !strings.Contains(got, "calculator") || p.window != nil {
		t.Fatal(got)
	}
	if _, err := os.Stat(p.draftPath); !os.IsNotExist(err) {
		t.Fatal("old window still on disk")
	}
	if got := ask("a digital clock"); !strings.Contains(got, "web_window") || p.window.Revision != 2 {
		t.Fatal(got)
	}
}

func TestLiveRequestsRejectStaticSubstitutes(t *testing.T) {
	p := sessionProvider{draftPath: filepath.Join(t.TempDir(), "window.json")}
	ask := func(prompt, model string) string {
		p.count++
		out, err := p.recordReply(huginn.CloudRequest{Mode: huginn.Othr, Prompt: prompt}, []byte(model))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := ask("make a clock angle calculator", strings.Replace(angleForm, "Clock", "Angle calculator", 1)); !strings.Contains(got, "web_window") {
		t.Fatal(got)
	}
	if err := p.renameWindow("My Angles"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p.draftPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ prompt, model string }{
		{"draw a dynamic clock window", angleForm},
		{"make a small window", angleForm},
		{"make a small window", strings.NewReplacer("Clock", "Panel", "Hour angle", "Live time").Replace(angleForm)},
		{"make a small window", strings.NewReplacer("Clock", "Panel", "Hour angle", "实时更新").Replace(angleForm)},
		{"what does it do?", `{"preview":"It is running and refreshing itself."}`},
		{"what does it do?", `{"preview":"Yes, it is running."}`},
		{"make a real-time CPU monitor", `{"reuse_window":true}`},
		{"is it updating in real time?", `{"preview":"Yes, it is showing the current time."}`},
		{"what does it do?", `{"preview":"It automatically updates every second."}`},
		{"what does it do?", `{"preview":"The hands are moving and showing the actual time."}`},
		{"make a CPU monitor window", angleForm},
		{"make it refresh on its own", `{"reuse_window":true}`},
		{"build a live stock ticker", `{"window":{"kind":"calculator"}}`},
	} {
		got := ask(tc.prompt, tc.model)
		after, err := os.ReadFile(p.draftPath)
		if err != nil || !bytes.Equal(before, after) || p.window.Title != "My Angles" ||
			!strings.Contains(got, "no live") || strings.Contains(got, "web_window") {
			t.Errorf("%s: %s; retained=%v", tc.prompt, got, bytes.Equal(before, after))
		}
	}
}
