package huginn

import (
	"context"
	"strings"
	"testing"
)

func TestCapabilityListAndCatalogIsolation(t *testing.T) {
	descriptions := Capabilities()
	descriptions[0].RelayPlan = false
	descriptions[0].Parameters = "arbitrary path"
	engine := Engine{
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			t.Fatal("capability list contacted the provider")
			return nil, nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("capability list launched an executor")
			return "", nil
		},
	}
	result, err := engine.Run(t.Context(), "$seid capabilities", true)
	if err != nil || result.Status != "" || result.Mode != Seid {
		t.Fatalf("capabilities: %+v, %v", result, err)
	}
	for _, line := range []string{
		"file.read mode=hugr via=command,plan effect=read-only args=/demo/PATH\n",
		"demo.list mode=hugr via=command,plan effect=read-only args=-\n",
		"system.status mode=seid via=command effect=read-only args=-\n",
		"debug.shell mode=seid via=command effect=interactive args=-\n",
		"capabilities.list mode=seid via=command effect=read-only args=-\n",
	} {
		if !strings.Contains(result.Output, line) {
			t.Errorf("missing capability %q in %q", line, result.Output)
		}
	}
}

func TestCatalogChecksModeSourceAndArguments(t *testing.T) {
	for _, tc := range []struct {
		action, path string
		mode         Mode
		relay        bool
		want         bool
	}{
		{ReadFile, "/demo/release-note", Hugr, true, true},
		{ReadFile, "/demo/../release-note", Hugr, true, false},
		{ReadFile, "", Hugr, false, false},
		{ReadFile, "/demo/release-note", Othr, true, false},
		{ListDemo, "", Hugr, true, true},
		{ListDemo, "/demo/subdir", Hugr, true, false},
		{DebugShell, "", Seid, false, true},
		{DebugShell, "", Seid, true, false},
		{DebugShell, "", Hugr, true, false},
		{ReadStatus, "", Hugr, false, false},
		{ReadCapabilities, "", Seid, false, true},
		{ReadCapabilities, "", Hugr, true, false},
		{"file.write", "/demo/release-note", Hugr, true, false},
	} {
		plan := Plan{Action: tc.action, Args: Arguments{Path: tc.path}}
		if got := capabilityAllows(plan, tc.mode, tc.relay); got != tc.want {
			t.Errorf("capabilityAllows(%+v, %q, %t) = %t; want %t", plan, tc.mode, tc.relay, got, tc.want)
		}
	}
}
