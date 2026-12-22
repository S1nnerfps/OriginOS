package windowview

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"originos/internal/huginn/memory"
)

func TestCalculatorPreservesControlIdentityAcrossStyles(t *testing.T) {
	var dark, light bytes.Buffer
	if _, err := RenderCalculator(&dark, nil, memory.Request{}); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderCalculator(&light, nil, memory.Request{Explicit: map[memory.Field]string{
		memory.Theme: "light", memory.Density: "compact",
	}}); err != nil {
		t.Fatal(err)
	}
	for _, html := range []string{dark.String(), light.String()} {
		for _, fragment := range []string{
			`<output id="calculator-display"`,
			`id="key-add"`,
			`aria-label="Divide" data-action="operator" data-value="/"`,
			`id="key-equals"`,
		} {
			if strings.Count(html, fragment) != 1 {
				t.Errorf("expected one occurrence of %s", fragment)
			}
		}
		if strings.Count(html, "<button ") != 18 {
			t.Error("incorrect number of semantic controls")
		}
	}
	if !strings.Contains(dark.String(), `<body class="theme-dark palette-mint font-inter density-comfortable border-thin">`) ||
		!strings.Contains(light.String(), `<body class="theme-light palette-mint font-inter density-compact border-thin">`) {
		t.Fatal("requested style did not reach HTML")
	}
}

func TestCalculatorResolvesRememberedStyleAndOverrides(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "preferences.json")
	store, err := memory.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	tools := memory.Scope{Kind: memory.Category, Name: "tools"}
	for field, value := range map[memory.Field]string{
		memory.Theme: "slate", memory.Palette: "violet", memory.Font: "mono",
		memory.Density: "compact", memory.Border: "strong",
	} {
		if err := store.Remember(tools, field, value, memory.ExplicitlyRemembered); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := memory.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	style, err := RenderCalculator(&html, reopened, memory.Request{Explicit: map[memory.Field]string{
		memory.Theme: "light",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), `<body class="theme-light palette-violet font-mono density-compact border-strong">`) ||
		style.Values[memory.Theme].Origin != memory.FromRequest ||
		style.Values[memory.Font].Origin != memory.FromMemory {
		t.Fatalf("unexpected resolved style: %+v", style)
	}
	records, err := reopened.Records()
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		if record.Field == memory.Theme && record.Value != "slate" {
			t.Fatalf("rendering changed a stored preference: %+v", record)
		}
	}
}

func TestCalculatorFailsBeforeOutputOnInvalidStyleOrConflict(t *testing.T) {
	var html bytes.Buffer
	style, err := RenderCalculator(&html, nil, memory.Request{Explicit: map[memory.Field]string{
		memory.Theme: `"></body><script>alert(1)</script>`,
	}})
	if err == nil || html.Len() != 0 || style.Values[memory.Theme].Origin != memory.FromRequest {
		t.Fatalf("invalid style: %+v, %v", style, err)
	}
	store, err := memory.Open(filepath.Join(t.TempDir(), "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	project := memory.Scope{Kind: memory.Project, Name: "OriginOS"}
	tools := memory.Scope{Kind: memory.Category, Name: "tools"}
	if err := store.Remember(project, memory.Theme, "light", memory.ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
	if err := store.Remember(tools, memory.Theme, "dark", memory.ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
	style, err = RenderCalculator(&html, store, memory.Request{Project: "OriginOS"})
	if err == nil || html.Len() != 0 || len(style.Conflicts[memory.Theme]) != 2 {
		t.Fatalf("conflicting style: %+v, %v", style, err)
	}
}
