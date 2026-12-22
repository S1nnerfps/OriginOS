package huginn

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"originos/internal/huginn/memory"
)

const calculatorWindow = "$o draft a calculator window"

func TestCalculatorDraftOnlyForGeneration(t *testing.T) {
	reply := `{"window":{"kind":"calculator"}}`
	engine := Engine{
		WindowMemory: openWindowMemory(t, filepath.Join(t.TempDir(), "windows.json")),
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			return []byte(reply), nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("window drafts must wait for a separate user action")
			return "", nil
		},
	}
	window, err := engine.RunWindow(t.Context(), calculatorWindow, WindowOptions{AllowCloud: true})
	if err != nil || window.Status != "" || window.Window == nil || window.Window.Kind != "calculator" {
		t.Fatalf("window draft: %+v, %v", window, err)
	}
	plain, err := engine.Run(t.Context(), calculatorWindow, true)
	if err != nil || plain.Status != "" || plain.Window == nil || plain.Window.Kind != "calculator" {
		t.Fatalf("plain generation: %+v, %v", plain, err)
	}
	read, err := engine.Run(t.Context(), "$h find the latest release note", true)
	if err != nil || read.Status != DUMBR || read.Window != nil {
		t.Fatalf("read intent received a window draft: %+v, %v", read, err)
	}
	for _, malformed := range []string{
		`{"window":{"kind":"terminal"}}`,
		`{"window":{"kind":"calculator","theme":"light"}}`,
		`{"window":{"kind":"calculator"},"preview":"extra"}`,
	} {
		reply = malformed
		window, err = engine.RunWindow(t.Context(), calculatorWindow, WindowOptions{AllowCloud: true})
		if err != nil || window.Status != DUMBR || window.Window != nil {
			t.Fatalf("invalid draft %s: %+v, %v", malformed, window, err)
		}
	}
}

func openWindowMemory(t *testing.T, filename string) *memory.Store {
	t.Helper()
	store, err := memory.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func remember(t *testing.T, store *memory.Store, scope memory.Scope, field memory.Field, value string) {
	t.Helper()
	if err := store.Remember(scope, field, value, memory.ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
}

func TestWindowPreflightAndConflict(t *testing.T) {
	store := openWindowMemory(t, filepath.Join(t.TempDir(), "windows.json"))
	category := memory.Scope{Kind: memory.Category, Name: "tools"}
	project := memory.Scope{Kind: memory.Project, Name: "OriginOS"}
	remember(t, store, category, memory.Theme, "muted dark")
	remember(t, store, category, memory.Border, "thin")
	engine := Engine{
		WindowMemory: store,
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			t.Fatal("preflight and conflicts should stay local")
			return nil, nil
		}),
	}
	options := WindowOptions{Style: memory.Request{Category: "tools", Project: "OriginOS"}}
	preflight, err := engine.RunWindow(t.Context(), calculatorWindow, options)
	if err != nil || preflight.Status != ERGI || preflight.Mode != Othr || preflight.Preview != "" {
		t.Fatalf("preflight: %+v, %v", preflight, err)
	}
	theme := preflight.Style.Values[memory.Theme]
	if theme.Value != "muted dark" || theme.Origin != memory.FromMemory ||
		len(theme.Memories) != 1 || theme.Memories[0].Scope != category {
		t.Fatalf("missing preflight provenance: %+v", theme)
	}
	remember(t, store, project, memory.Theme, "light")
	options.AllowCloud = true
	conflict, err := engine.RunWindow(t.Context(), calculatorWindow, options)
	if err != nil || conflict.Status != DEYFTH || len(conflict.Style.Conflicts[memory.Theme]) != 2 {
		t.Fatalf("conflict: %+v, %v", conflict, err)
	}
	if _, ok := conflict.Style.Values[memory.Theme]; ok {
		t.Fatal("a conflicting theme was applied")
	}
	if result, err := engine.RunWindow(t.Context(), "$s status", options); err != nil || result.Mode != Seid || result.Status != ERGI {
		t.Fatalf("system command entered the window flow: %+v, %v", result, err)
	}
}

func TestWindowUsesOnlyApprovedMemory(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "windows.json")
	store := openWindowMemory(t, filename)
	category := memory.Scope{Kind: memory.Category, Name: "tools"}
	remember(t, store, category, memory.Theme, "muted dark")
	remember(t, store, category, memory.Border, "thin")
	remember(t, store, memory.Scope{Kind: memory.Global}, memory.Font, "Inter")
	remember(t, store, memory.Scope{Kind: memory.Category, Name: "notes"}, memory.Palette, "ochre")
	var requests []string
	engine := Engine{
		WindowMemory: openWindowMemory(t, filename),
		Cloud: providerFunc(func(_ context.Context, req CloudRequest) ([]byte, error) {
			data, err := json.Marshal(req)
			if err != nil {
				return nil, err
			}
			requests = append(requests, string(data))
			return []byte(`{"preview":"calculator draft"}`), nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("generated preview must not dispatch a local operation")
			return "", nil
		},
	}
	options := WindowOptions{
		Style:      memory.Request{Category: "tools", Explicit: map[memory.Field]string{memory.Theme: "light"}},
		AllowCloud: true,
		ApprovedPreferences: map[memory.Field]string{
			memory.Border: "thin",
		},
	}
	const lightWindow = "$othr draft a light calculator window"
	got, err := engine.RunWindow(t.Context(), lightWindow, options)
	if err != nil || got.Status != "" || got.Preview != "calculator draft" || got.Mode != Othr {
		t.Fatalf("window result: %+v, %v", got, err)
	}
	if theme := got.Style.Values[memory.Theme]; theme.Value != "light" || theme.Origin != memory.FromRequest {
		t.Fatalf("explicit style was not applied: %+v", theme)
	}
	if font := got.Style.Values[memory.Font]; font.Value != "Inter" || font.Origin != memory.FromMemory {
		t.Fatalf("missing local-only preference: %+v", font)
	}
	// Changing or deleting a preference after preflight invalidates its old approval.
	remember(t, store, category, memory.Border, "thick")
	stale, err := engine.RunWindow(t.Context(), lightWindow, options)
	if err != nil || stale.Status != DEYFTH || stale.Style.Values[memory.Border].Value != "thick" {
		t.Fatalf("stale approval: %+v, %v", stale, err)
	}
	if removed, err := store.Forget(category, memory.Border); err != nil || !removed {
		t.Fatalf("forget: removed=%t err=%v", removed, err)
	}
	deleted, err := engine.RunWindow(t.Context(), lightWindow, options)
	if err != nil || deleted.Status != DEYFTH {
		t.Fatalf("deleted approval: %+v, %v", deleted, err)
	}
	options.ApprovedPreferences = map[memory.Field]string{memory.Theme: "light"}
	override, err := engine.RunWindow(t.Context(), lightWindow, options)
	if err != nil || override.Status != DEYFTH {
		t.Fatalf("a request value entered the memory projection: %+v, %v", override, err)
	}
	options.ApprovedPreferences = nil
	options.Style.PauseMemory = true
	paused, err := engine.RunWindow(t.Context(), lightWindow, options)
	if err != nil || paused.Status != "" || paused.Preview != "calculator draft" || len(paused.Style.Values) != 1 {
		t.Fatalf("paused: %+v, %v", paused, err)
	}
	if _, err := engine.Run(t.Context(), calculatorWindow, true); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"mode":"othr","prompt":"draft a light calculator window","window_preferences":{"border":"thin"}}`,
		`{"mode":"othr","prompt":"draft a light calculator window"}`,
		`{"mode":"othr","prompt":"draft a calculator window"}`,
	}
	if !reflect.DeepEqual(requests, want) {
		t.Fatalf("provider payloads = %v; want %v", requests, want)
	}
}
