package huginn

import (
	"slices"
	"strings"
	"unicode"

	"originos/internal/huginn/memory"
)

// WindowPresetOption is the public capability of a built-in window that fits
// the request. Providers can present these options in their prompts.
type WindowPresetOption struct {
	Kind        string
	Description string
}

type windowPreset struct {
	option   WindowPresetOption
	targets  []string
	features []string
	styles   map[memory.Field][]string
}

var windowPresets = []windowPreset{
	{
		option:  WindowPresetOption{"calculator", "basic arithmetic: addition, subtraction, multiplication and division"},
		targets: []string{"calculator", "cal", "calc"},
		features: []string{"arithmetic", "four", "function", "add", "addition", "adding", "subtract", "subtraction", "subtracting",
			"multiply", "multiplication", "multiplying", "divide", "division", "dividing"},
		styles: map[memory.Field][]string{memory.Theme: {"light", "dark", "muted dark"}},
	},
}

var presetRequestWords = []string{
	"a", "an", "the", "me", "please", "now", "can", "you", "i", "want", "need",
	"draft", "show", "display", "open", "use", "window", "built", "in", "basic", "simple", "for", "with", "and",
}

func (p windowPreset) covers(request CloudRequest) bool {
	if request.Mode != Othr {
		return false
	}
	for field, value := range request.WindowPreferences {
		if !slices.Contains(p.styles[field], value) {
			return false
		}
	}
	prompt := strings.ToLower(strings.TrimSpace(request.Prompt))
	if explicit, ok := strings.CutPrefix(prompt, "explicit window style: "); ok {
		parts := strings.Split(explicit, "; ")
		if len(parts) < 2 {
			return false
		}
		for _, style := range parts[:len(parts)-1] {
			field, value, paired := strings.Cut(style, "=")
			if !paired || !slices.Contains(p.styles[memory.Field(field)], value) {
				return false
			}
		}
		prompt = parts[len(parts)-1]
	}
	for _, char := range prompt {
		if !unicode.IsSpace(char) && !unicode.IsLetter(char) && char != ',' && char != '.' && char != '?' {
			return false
		}
	}
	hasTarget := false
	for _, word := range strings.FieldsFunc(prompt, func(char rune) bool { return !unicode.IsLetter(char) }) {
		switch {
		case slices.Contains(p.targets, word):
			hasTarget = true
		case slices.Contains(p.features, word), slices.Contains(presetRequestWords, word):
		default:
			return false
		}
	}
	return hasTarget
}

func knownWindowPreset(kind string) bool {
	return slices.ContainsFunc(windowPresets, func(p windowPreset) bool { return p.option.Kind == kind })
}

// EligibleWindowPresets gives conservative, positive coverage. Unrecognized
// requirements still go to the provider for generation or clarification.
func EligibleWindowPresets(request CloudRequest) []WindowPresetOption {
	var eligible []WindowPresetOption
	for _, preset := range windowPresets {
		if preset.covers(request) {
			eligible = append(eligible, preset.option)
		}
	}
	return eligible
}

// CheckWindowPresetReply runs at the provider boundary even when the prompt
// already limited the allowed preset choices. An unknown or wrong-mode
// preset becomes an invalid reply. Other reply types keep their own handlers.
func CheckWindowPresetReply(request CloudRequest, data []byte) []byte {
	reply, valid := decodeReply(data)
	if !valid || reply.Window == nil {
		return data
	}
	if request.Mode != Othr {
		return nil
	}
	for _, preset := range windowPresets {
		if preset.option.Kind != reply.Window.Kind {
			continue
		}
		if preset.covers(request) {
			return data
		}
		return []byte(`{"question":"The selected built-in window does not demonstrably cover the whole request. What runtime should a new code draft target?"}`)
	}
	return nil
}
