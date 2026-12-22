package huginn

import (
	"context"

	"originos/internal/huginn/memory"
)

type WindowOptions struct {
	Style      memory.Request
	AllowCloud bool
	// Approvals name exact remembered values approved for this request.
	ApprovedPreferences map[memory.Field]string
}

// WindowDraft selects a locally implemented window preset.
type WindowDraft struct {
	Kind string `json:"kind"`
}

type WindowResult struct {
	Result
	Style memory.Resolution
}

// RunWindow resolves a window's style and optionally generates a draft. The
// caller can inspect Style locally before allowing a cloud request.
func (e Engine) RunWindow(ctx context.Context, line string, options WindowOptions) (WindowResult, error) {
	if err := ctx.Err(); err != nil {
		return WindowResult{}, err
	}
	request, result := commandRequest(line)
	window := WindowResult{Result: result}
	if result.Status != "" {
		return window, nil
	}
	if request.Mode != Othr {
		window.Status, window.Message = ERGI, "Use $o to request a window draft."
		return window, nil
	}
	if e.WindowMemory == nil {
		window.Status, window.Message = ERGI, "Window preference store is unavailable."
		return window, nil
	}
	style, err := e.WindowMemory.Resolve(options.Style)
	if err != nil {
		return window, err
	}
	window.Style = style
	if len(style.Conflicts) > 0 {
		window.Status, window.Message = DEYFTH, "Choose between the matching window preferences."
		return window, nil
	}
	if options.AllowCloud && len(options.ApprovedPreferences) > 0 {
		request.WindowPreferences = make(map[memory.Field]string, len(options.ApprovedPreferences))
		for field, value := range options.ApprovedPreferences {
			current, ok := style.Values[field]
			if !ok || current.Origin != memory.FromMemory || current.Value != value {
				window.Status, window.Message = DEYFTH, "Review the current window preferences before sending them."
				return window, nil
			}
			request.WindowPreferences[field] = value
		}
	}
	window.Result, err = e.runCloud(ctx, request, options.AllowCloud)
	return window, err
}
