// Package windowview renders known OriginOS controls as offline host previews.
package windowview

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"maps"
	"strings"

	"originos/internal/huginn/memory"
)

//go:embed calculator.html
var calculatorHTML string

var calculatorTemplate = template.Must(template.New("calculator").Parse(calculatorHTML))

type control struct {
	ID     string
	Label  string
	Name   string
	Action string
	Value  string
	Kind   string
	Wide   bool
}

var calculatorKeys = []control{
	{ID: "clear", Label: "AC", Name: "Clear", Action: "clear", Kind: "utility", Wide: true},
	{ID: "sign", Label: "±", Name: "Change sign", Action: "sign", Kind: "utility"},
	{ID: "divide", Label: "÷", Name: "Divide", Action: "operator", Value: "/", Kind: "operator"},
	digit("7"), digit("8"), digit("9"),
	{ID: "multiply", Label: "×", Name: "Multiply", Action: "operator", Value: "*", Kind: "operator"},
	digit("4"), digit("5"), digit("6"),
	{ID: "subtract", Label: "−", Name: "Subtract", Action: "operator", Value: "-", Kind: "operator"},
	digit("1"), digit("2"), digit("3"),
	{ID: "add", Label: "+", Name: "Add", Action: "operator", Value: "+", Kind: "operator"},
	{ID: "digit-0", Label: "0", Name: "0", Action: "digit", Value: "0", Wide: true},
	{ID: "decimal", Label: ".", Name: "Decimal point", Action: "decimal"},
	{ID: "equals", Label: "=", Name: "Equals", Action: "equals", Kind: "equals"},
}

func digit(value string) control {
	return control{ID: "digit-" + value, Label: value, Name: value, Action: "digit", Value: value}
}

var styleOptions = []struct {
	field   memory.Field
	initial string
	classes map[string]string
}{
	{memory.Theme, "muted dark", map[string]string{"muted dark": "theme-dark", "slate": "theme-dark", "dark": "theme-dark", "light": "theme-light"}},
	{memory.Palette, "mint", map[string]string{"mint": "palette-mint", "slate": "palette-slate", "violet": "palette-violet", "amber": "palette-amber"}},
	{memory.Font, "inter", map[string]string{"inter": "font-inter", "system": "font-system", "mono": "font-mono", "serif": "font-serif"}},
	{memory.Density, "comfortable", map[string]string{"comfortable": "density-comfortable", "compact": "density-compact"}},
	{memory.Border, "thin", map[string]string{"thin": "border-thin", "strong": "border-strong", "none": "border-none"}},
}

// RenderCalculator applies local preferences to the known calculator control
// tree. It returns the selected values and provenance for the host to inspect.
func RenderCalculator(out io.Writer, store *memory.Store, request memory.Request) (memory.Resolution, error) {
	if request.Category == "" {
		request.Category = "tools"
	}
	defaults := make(map[memory.Field]string, len(styleOptions))
	for _, option := range styleOptions {
		defaults[option.field] = option.initial
	}
	maps.Copy(defaults, request.Defaults)
	request.Defaults = defaults
	if store == nil {
		request.PauseMemory = true
		store = &memory.Store{}
	}
	resolution, err := store.Resolve(request)
	if err != nil {
		return resolution, err
	}
	classes := make([]string, 0, len(styleOptions))
	for _, option := range styleOptions {
		if len(resolution.Conflicts[option.field]) > 0 {
			return resolution, fmt.Errorf("conflicting window preferences for %s; choose an explicit value", option.field)
		}
		value := resolution.Values[option.field].Value
		class := option.classes[strings.ToLower(value)]
		if class == "" {
			return resolution, fmt.Errorf("unsupported window %s %q", option.field, value)
		}
		classes = append(classes, class)
	}
	return resolution, calculatorTemplate.Execute(out, struct {
		Classes string
		Keys    []control
	}{strings.Join(classes, " "), calculatorKeys})
}
