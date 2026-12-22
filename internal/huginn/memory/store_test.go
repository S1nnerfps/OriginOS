package memory

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func openTestStore(t *testing.T, filename string) *Store {
	t.Helper()
	store, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPreferenceLifecycleAcrossProcesses(t *testing.T) {
	const reloadPathEnv = "ORIGINOS_TEST_PREFERENCE_RELOAD_PATH"
	scope := Scope{Kind: Category, Name: "tools"}
	if filename := os.Getenv(reloadPathEnv); filename != "" {
		store := openTestStore(t, filename)
		records, err := store.Records()
		if err != nil || len(records) != 1 {
			t.Fatalf("restarted process: records=%+v err=%v", records, err)
		}
		record := records[0]
		if record.Scope != scope || record.Field != Theme || record.Value != "低饱和深色" ||
			record.Source != ConfirmedSuggestion || record.UpdatedAt.IsZero() {
			t.Fatalf("unexpected persisted preference: %+v", record)
		}
		return
	}
	filename := filepath.Join(t.TempDir(), "preferences.json")
	store := openTestStore(t, filename)
	if records, err := store.Records(); err != nil || len(records) != 0 {
		t.Fatalf("new store: records=%+v err=%v", records, err)
	}
	if err := store.Remember(scope, Theme, "light", ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
	if err := store.Remember(scope, Theme, "低饱和深色", ConfirmedSuggestion); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestPreferenceLifecycleAcrossProcesses$")
	child.Env = append(os.Environ(), reloadPathEnv+"="+filename)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("restart: %v\n%s", err, output)
	}
	if removed, err := store.Forget(scope, Theme); err != nil || !removed {
		t.Fatalf("forget: removed=%t err=%v", removed, err)
	}
	reopened := openTestStore(t, filename)
	if records, err := reopened.Records(); err != nil || len(records) != 0 {
		t.Fatalf("forget after reopen: records=%+v err=%v", records, err)
	}
	if removed, err := reopened.Forget(scope, Theme); err != nil || removed {
		t.Fatalf("repeat forget: removed=%t err=%v", removed, err)
	}
}

func TestInvalidOrCorruptStorePreserved(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "preferences.json")
	store := openTestStore(t, filename)
	scope := Scope{Kind: Global}
	for _, value := range []string{"", "  dark ", "dark\nlight", "dark\x1b", "dark\xff"} {
		if err := store.Remember(scope, Theme, value, ExplicitlyRemembered); err == nil {
			t.Fatalf("accepted invalid string %q", value)
		}
	}
	if err := store.Remember(scope, Theme, "dark", Source("model")); err == nil {
		t.Fatal("accepted unconfirmed source")
	}
	if err := store.Remember(scope, Field("arbitrary"), "dark", ExplicitlyRemembered); err == nil {
		t.Fatal("accepted unknown field")
	}
	if err := store.Remember(scope, Theme, "dark", ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
	records, err := store.Records()
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := json.Marshal(snapshot{Version: schemaVersion, Records: append(records, records[0])})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		content []byte
	}{
		{"partial", []byte(`{"version":1,"records":[`)},
		{"invalid UTF-8", []byte{0xff}},
		{"unknown version", []byte(`{"version":7,"records":[]}`)},
		{"second value", []byte(`{"version":1,"records":[]} null`)},
		{"duplicate", duplicate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filename, tc.content, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(filename); err == nil {
				t.Fatal("opened an invalid preference file")
			}
			if err := store.Remember(scope, Theme, "light", ExplicitlyRemembered); err == nil {
				t.Fatal("overwrote an invalid preference file")
			}
			if after, err := os.ReadFile(filename); err != nil || !bytes.Equal(after, tc.content) {
				t.Fatalf("existing bytes changed: %s, %v", after, err)
			}
		})
	}
}

func TestConcurrentHandlesKeepUpdates(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "preferences.json")
	first, second := openTestStore(t, filename), openTestStore(t, filename)
	scope := Scope{Kind: Project, Name: "OriginOS"}
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := first.Remember(scope, Font, "Inter", ExplicitlyRemembered); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if err := second.Remember(scope, Density, "compact", ConfirmedSuggestion); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if records, err := first.Records(); err != nil || len(records) != 2 {
		t.Fatalf("concurrent updates: records=%+v err=%v", records, err)
	}
}
