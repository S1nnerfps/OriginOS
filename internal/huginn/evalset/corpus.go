// Package evalset defines the synthetic inputs permitted in the live smoke test.
package evalset

import (
	"originos/internal/huginn"
	"originos/internal/huginn/memory"
)

const (
	ReadPrompt        = "Find the latest release note and show its contents."
	UnsupportedPrompt = "Create an entirely new application."
	WindowPrompt      = "Draft a calculator window."
	WindowTheme       = "muted dark"
)

// Case returns an empty label for any request outside the fixed live corpus.
func Case(request huginn.CloudRequest) string {
	switch {
	case request.Mode == huginn.Hugr && len(request.WindowPreferences) == 0:
		switch request.Prompt {
		case ReadPrompt:
			return "planned_file"
		case UnsupportedPrompt:
			return "unsupported_intent"
		}
	case request.Mode == huginn.Othr && request.Prompt == WindowPrompt &&
		len(request.WindowPreferences) == 1 && request.WindowPreferences[memory.Theme] == WindowTheme:
		return "window_with_preference"
	}
	return ""
}
