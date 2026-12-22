package memory

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResolveWindowPreferences(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "preferences.json")
	store := openTestStore(t, filename)
	global := Scope{Kind: Global}
	tools := Scope{Kind: Category, Name: "tools"}
	notes := Scope{Kind: Category, Name: "notes"}
	project := Scope{Kind: Project, Name: "OriginOS"}
	for _, fixture := range []struct {
		scope Scope
		field Field
		value string
	}{
		{global, Theme, "system"},
		{global, Font, "Inter"},
		{tools, Theme, "muted dark"},
		{tools, Density, "compact"},
		{tools, Border, "thin"},
		{notes, Palette, "ochre"},
		{project, Density, "compact"},
	} {
		if err := store.Remember(fixture.scope, fixture.field, fixture.value, ExplicitlyRemembered); err != nil {
			t.Fatal(err)
		}
	}
	store = openTestStore(t, filename)
	request := Request{
		Project: "OriginOS", Category: "tools",
		Explicit: map[Field]string{Theme: "light"},
		Defaults: map[Field]string{Font: "default", Palette: "monochrome", Density: "comfortable"},
	}
	resolved, err := store.Resolve(request)
	if err != nil || len(resolved.Conflicts) != 0 {
		t.Fatalf("resolve: %+v, %v", resolved, err)
	}
	for field, want := range map[Field]Selection{
		Theme:   {Value: "light", Origin: FromRequest},
		Palette: {Value: "monochrome", Origin: FromDefault},
		Font:    {Value: "Inter", Origin: FromMemory},
		Border:  {Value: "thin", Origin: FromMemory},
		Density: {Value: "compact", Origin: FromMemory},
	} {
		got := resolved.Values[field]
		if got.Value != want.Value || got.Origin != want.Origin {
			t.Fatalf("%s: got %+v; want %+v", field, got, want)
		}
	}
	matches := resolved.Values[Density].Memories
	if len(matches) != 2 || matches[0].Scope != project || matches[1].Scope != tools {
		t.Fatalf("matching preferences lacked provenance: %+v", matches)
	}
	request.Explicit = nil
	resolved, err = store.Resolve(request)
	if err != nil || resolved.Values[Theme].Value != "muted dark" {
		t.Fatalf("request override became persistent: %+v, %v", resolved, err)
	}
	if removed, err := store.Forget(tools, Theme); err != nil || !removed {
		t.Fatalf("forget: %t, %v", removed, err)
	}
	resolved, err = store.Resolve(request)
	if err != nil || resolved.Values[Theme].Value != "system" {
		t.Fatalf("deleted preference still applied: %+v, %v", resolved, err)
	}
}

func TestResolveConflictsAndPause(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "preferences.json")
	store := openTestStore(t, filename)
	project := Scope{Kind: Project, Name: "OriginOS"}
	category := Scope{Kind: Category, Name: "tools"}
	for scope, value := range map[Scope]string{{Kind: Global}: "system", project: "light", category: "dark"} {
		if err := store.Remember(scope, Theme, value, ConfirmedSuggestion); err != nil {
			t.Fatal(err)
		}
	}
	request := Request{Project: "OriginOS", Category: "tools", Defaults: map[Field]string{Theme: "neutral"}}
	got, err := store.Resolve(request)
	conflict := got.Conflicts[Theme]
	if _, applied := got.Values[Theme]; err != nil || applied || len(conflict) != 2 ||
		conflict[0].Scope != project || conflict[1].Scope != category {
		t.Fatalf("expected a project/category conflict: %+v, %v", got, err)
	}
	request.Explicit = map[Field]string{Theme: "custom"}
	got, err = store.Resolve(request)
	if want := (Selection{Value: "custom", Origin: FromRequest}); err != nil ||
		len(got.Conflicts) != 0 || !reflect.DeepEqual(got.Values[Theme], want) {
		t.Fatalf("explicit choice did not settle conflict: %+v, %v", got, err)
	}
	// Pausing memory bypasses even the disk read. The user's request and
	// system defaults remain available independently of the preference file.
	if err := os.WriteFile(filename, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(request); err == nil {
		t.Fatal("accepted corrupt preferences with memory enabled")
	}
	request.PauseMemory = true
	request.Explicit = map[Field]string{Font: "Inter"}
	got, err = store.Resolve(request)
	if err != nil || len(got.Conflicts) != 0 || got.Values[Theme].Origin != FromDefault ||
		got.Values[Theme].Value != "neutral" || got.Values[Font].Origin != FromRequest {
		t.Fatalf("pause: %+v, %v", got, err)
	}
}
