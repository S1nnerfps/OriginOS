// Command huginn-window writes the offline OriginOS calculator preview to stdout.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"originos/internal/huginn/memory"
	"originos/internal/huginn/windowview"
)

func run(args []string, out, diagnostics io.Writer) error {
	flags := flag.NewFlagSet("huginn-window", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	prefs := flags.String("prefs", "", "existing host preference file")
	project := flags.String("project", "", "project scope for remembered preferences")
	pause := flags.Bool("pause-memory", false, "use explicit and default style without reading preferences")
	theme := flags.String("theme", "", "muted dark, dark, slate or light")
	palette := flags.String("palette", "", "mint, slate, violet or amber")
	font := flags.String("font", "", "inter, system, mono or serif")
	density := flags.String("density", "", "comfortable or compact")
	border := flags.String("border", "", "thin, strong or none")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("huginn-window accepts flags only")
	}
	var store *memory.Store
	if *prefs != "" && !*pause {
		var err error
		store, err = memory.Open(*prefs)
		if err != nil {
			return err
		}
	}
	explicit := make(map[memory.Field]string)
	for field, value := range map[memory.Field]string{
		memory.Theme: *theme, memory.Palette: *palette, memory.Font: *font,
		memory.Density: *density, memory.Border: *border,
	} {
		if value != "" {
			explicit[field] = value
		}
	}
	_, err := windowview.RenderCalculator(out, store, memory.Request{
		Project: *project, Explicit: explicit, PauseMemory: *pause,
	})
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "huginn-window:", err)
		os.Exit(1)
	}
}
