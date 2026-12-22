// Package memory stores confirmed window preferences and resolves task defaults.
package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type Field string

const (
	Theme   Field = "theme"
	Palette Field = "palette"
	Font    Field = "font"
	Density Field = "density"
	Border  Field = "border"
)

type ScopeKind string

const (
	Global   ScopeKind = "global"
	Project  ScopeKind = "project"
	Category ScopeKind = "category"
)

type Scope struct {
	Kind ScopeKind `json:"kind"`
	Name string    `json:"name,omitempty"`
}

type Source string

const (
	ExplicitlyRemembered Source = "explicitly_remembered"
	ConfirmedSuggestion  Source = "confirmed_suggestion"
)

type Record struct {
	Scope     Scope     `json:"scope"`
	Field     Field     `json:"field"`
	Value     string    `json:"value"`
	Source    Source    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Store struct {
	filename string
}

type snapshot struct {
	Version int      `json:"version"`
	Records []Record `json:"records"`
}

const (
	schemaVersion    = 1
	maxSnapshotBytes = 256 * 1024
)

// Serialize read-modify-write operations across handles in the owning host process.
var storeMu sync.Mutex

// Open loads a preference store or prepares a new store at filename. The parent
// directory belongs to the caller. An absent file is created on the first save.
func Open(filename string) (*Store, error) {
	if filename == "" {
		return nil, errors.New("missing preference store filename")
	}
	filename, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}
	store := &Store{filename: filename}
	if _, err := store.Records(); err != nil {
		return nil, err
	}
	return store, nil
}

// Records returns a snapshot of the current preferences.
func (s *Store) Records() ([]Record, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	state, err := s.load()
	return state.Records, err
}

// Remember creates or replaces a preference after the caller confirms its source.
func (s *Store) Remember(scope Scope, field Field, value string, source Source) error {
	record := Record{
		Scope: scope, Field: field, Value: value, Source: source, UpdatedAt: time.Now().UTC(),
	}
	if err := validateRecord(record); err != nil {
		return err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	state, err := s.load()
	if err != nil {
		return err
	}
	for i, old := range state.Records {
		if old.Scope == scope && old.Field == field {
			state.Records[i] = record
			return s.save(state)
		}
	}
	state.Records = append(state.Records, record)
	return s.save(state)
}

// Forget removes a single preference. Its return value reports whether it existed.
func (s *Store) Forget(scope Scope, field Field) (bool, error) {
	if !validScope(scope) || !validField(field) {
		return false, errors.New("invalid preference scope or field")
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	state, err := s.load()
	if err != nil {
		return false, err
	}
	for i, old := range state.Records {
		if old.Scope == scope && old.Field == field {
			state.Records = append(state.Records[:i], state.Records[i+1:]...)
			if err := s.save(state); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) load() (snapshot, error) {
	file, err := os.Open(s.filename)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{Version: schemaVersion, Records: []Record{}}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxSnapshotBytes+1))
	if err != nil {
		return snapshot{}, err
	}
	if len(content) > maxSnapshotBytes {
		return snapshot{}, errors.New("preference store exceeds the size limit")
	}
	if !utf8.Valid(content) {
		return snapshot{}, errors.New("preference store contains invalid UTF-8")
	}
	var state snapshot
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return snapshot{}, fmt.Errorf("read preference store: %w", err)
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF || state.Version != schemaVersion || state.Records == nil {
		return snapshot{}, errors.New("invalid preference store format or version")
	}
	seen := make(map[recordKey]bool, len(state.Records))
	for _, record := range state.Records {
		if err := validateRecord(record); err != nil {
			return snapshot{}, err
		}
		key := recordKey{record.Scope, record.Field}
		if seen[key] {
			return snapshot{}, errors.New("duplicate preference in store")
		}
		seen[key] = true
	}
	return state, nil
}

func (s *Store) save(state snapshot) error {
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if len(content)+1 > maxSnapshotBytes {
		return errors.New("preference store exceeds the size limit")
	}
	temp, err := os.CreateTemp(filepath.Dir(s.filename), ".preferences-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(append(content, '\n'))
	syncErr := temp.Sync()
	closeErr := temp.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(temp.Name(), s.filename)
}

type recordKey struct {
	scope Scope
	field Field
}

func validateRecord(record Record) error {
	if !validScope(record.Scope) || !validField(record.Field) || !validText(record.Value, 256) {
		return errors.New("invalid preference scope, field or value")
	}
	if (record.Source != ExplicitlyRemembered && record.Source != ConfirmedSuggestion) || record.UpdatedAt.IsZero() {
		return errors.New("preference needs a confirmed source and timestamp")
	}
	return nil
}

func validField(field Field) bool {
	switch field {
	case Theme, Palette, Font, Density, Border:
		return true
	default:
		return false
	}
}

func validScope(scope Scope) bool {
	switch scope.Kind {
	case Global:
		return scope.Name == ""
	case Project, Category:
		return validText(scope.Name, 80)
	default:
		return false
	}
}

func validText(text string, maxBytes int) bool {
	return len(text) <= maxBytes && text != "" && strings.TrimSpace(text) == text &&
		utf8.ValidString(text) && strings.IndexFunc(text, unicode.IsControl) == -1
}
