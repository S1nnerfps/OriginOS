package huginn

import (
	"slices"
	"strings"
	"testing"

	"originos/internal/huginn/memory"
)

func TestWindowPresetCoversWholeRequest(t *testing.T) {
	for _, sample := range []struct {
		prompt string
		prefs  map[memory.Field]string
		fits   bool
	}{
		{"draft a cal window now", nil, true},
		{"Show a calculator for add, subtract, multiply and divide.", nil, true},
		{"Explicit window style: theme=light; draft a calculator window", nil, true},
		{"draft a calculator", map[memory.Field]string{memory.Theme: "muted dark"}, true},
		{"write a science cal window for add, exp, sin, do f' for f(x) and so on", nil, false},
		{"draft a calculator with a history of each operation", nil, false},
		{"draft a calculator with ^", nil, false},
		{"write a calculator window", nil, false},
		{"draft a calculator", map[memory.Field]string{memory.Font: "Inter"}, false},
		{"Explicit window style: theme=light; font=Inter; draft a calculator", nil, false},
		{"draft a timer window with lap history", nil, false},
	} {
		request := CloudRequest{Mode: Othr, Prompt: sample.prompt, WindowPreferences: sample.prefs}
		opts := EligibleWindowPresets(request)
		fits := slices.ContainsFunc(opts, func(p WindowPresetOption) bool { return p.Kind == "calculator" })
		if fits != sample.fits {
			t.Errorf("eligible presets for %q with %v = %v, want calculator eligible: %t",
				sample.prompt, sample.prefs, opts, sample.fits)
		}
	}
}

func TestCoverageWorksForAnotherPreset(t *testing.T) {
	timer := windowPreset{
		option:   WindowPresetOption{"timer", "countdown"},
		targets:  []string{"timer"},
		features: []string{"countdown"},
		styles:   map[memory.Field][]string{memory.Palette: {"ochre"}},
	}
	input := CloudRequest{Mode: Othr, Prompt: "draft a timer window with countdown",
		WindowPreferences: map[memory.Field]string{memory.Palette: "ochre"}}
	if !timer.covers(input) {
		t.Fatal("timer should accept its own supported capabilities")
	}
	input.Prompt = "draft a timer window with countdown and laps"
	if timer.covers(input) {
		t.Fatal("unsupported lap history slipped through")
	}
}

func TestCheckWindowPresetReply(t *testing.T) {
	basic := CloudRequest{Mode: Othr, Prompt: "draft a cal window now"}
	extra := CloudRequest{Mode: Othr, Prompt: "draft a timer window with lap history"}
	preset := []byte(`{"window":{"kind":"calculator"}}`)
	if got := string(CheckWindowPresetReply(basic, preset)); got != string(preset) {
		t.Fatalf("eligible reply changed: %s", got)
	}
	if got := string(CheckWindowPresetReply(extra, preset)); !strings.HasPrefix(got, `{"question":`) {
		t.Fatalf("misplaced calculator was not replaced with clarification: %s", got)
	}
	if got := CheckWindowPresetReply(extra, []byte(`{"window":{"kind":"timer"}}`)); got != nil {
		t.Fatalf("unregistered timer produced a runnable reply: %s", got)
	}
	wrongMode := CloudRequest{Mode: Hugr, Prompt: basic.Prompt}
	if got := CheckWindowPresetReply(wrongMode, preset); got != nil {
		t.Fatalf("non-generation mode retained a window reply: %s", got)
	}
	code := []byte(`{"code":{"language":"python","source":"print('timer')"}}`)
	if got := string(CheckWindowPresetReply(extra, code)); got != string(code) {
		t.Fatalf("legitimate source draft changed: %s", got)
	}
}
