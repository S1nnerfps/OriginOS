// Package generated defines the data accepted by the interactive window renderer.
package generated

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Input declares an editable field. Formulas refer to its ID, not the label.
type Input struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default string `json:"default"`
}

// Action pairs a button with a formula interpreted by the window renderer.
type Action struct {
	Label   string `json:"label"`
	Formula string `json:"formula"`
}

// Window is the renderer contract. Only the local planner can attach a clock.
// Decode intentionally accepts the narrower numeric form schema from providers.
type Window struct {
	Vector   *Vector  `json:"vector,omitempty"`
	Title    string   `json:"title"`
	Inputs   []Input  `json:"inputs"`
	Actions  []Action `json:"actions"`
	Revision int      `json:"revision,omitempty"`
	Theme    string   `json:"theme,omitempty"`
	Clock    *Clock   `json:"clock,omitempty"`
}

var (
	titlePattern   = regexp.MustCompile(`^[ -~]{1,64}$`)
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,11}$`)
	formulaPattern = regexp.MustCompile(`^[A-Za-z0-9_+*/^()., -]{1,96}$`)
	errWindow      = errors.New("invalid generated window")
)

// ValidTitle reports whether a title fits the browser protocol. The guest
// RAMFB title has a separate, shorter limit.
func ValidTitle(value string) bool {
	return titlePattern.MatchString(value) && strings.TrimSpace(value) == value
}

func validLabel(label string) bool {
	count := utf8.RuneCountInString(label)
	return count > 0 && count <= 40 && strings.TrimSpace(label) != "" &&
		strings.IndexFunc(label, func(c rune) bool { return !unicode.IsPrint(c) }) < 0
}

// Decode returns nil, nil for other reply types. A generated window must be
// the sole payload and may only contain the public renderer fields.
func Decode(data []byte) (*Window, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if _, ok := fields["generated_window"]; !ok {
		return nil, nil
	}
	var reply struct {
		Window *struct {
			Vector  *Vector  `json:"vector,omitempty"`
			Title   string   `json:"title"`
			Inputs  []Input  `json:"inputs"`
			Actions []Action `json:"actions"`
		} `json:"generated_window"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reply) != nil || decoder.Decode(new(any)) != io.EOF || reply.Window == nil {
		return nil, errWindow
	}
	source := reply.Window
	if source.Vector != nil {
		if !ValidTitle(source.Title) || external.MatchString(strings.ToLower(source.Title)) || !source.Vector.valid() || len(source.Inputs) > 0 || len(source.Actions) > 0 {
			return nil, errWindow
		}
		return &Window{Title: source.Title, Vector: source.Vector, Inputs: []Input{}, Actions: []Action{}}, nil
	}
	window := Window{Title: source.Title, Inputs: source.Inputs, Actions: source.Actions}
	if !ValidTitle(window.Title) || len(window.Inputs) > 6 || len(window.Actions) == 0 || len(window.Actions) > 12 {
		return nil, errWindow
	}
	ids := map[string]bool{}
	for _, input := range window.Inputs {
		if !idPattern.MatchString(input.ID) || ids[input.ID] || !validLabel(input.Label) ||
			(input.Default != "" && !formulaPattern.MatchString(input.Default)) {
			return nil, errWindow
		}
		ids[input.ID] = true
	}
	for _, action := range window.Actions {
		if !validLabel(action.Label) || !formulaPattern.MatchString(action.Formula) {
			return nil, errWindow
		}
	}
	return &window, nil
}
