package huginn

import (
	"fmt"
	"slices"
	"strings"
)

const (
	ReadCapabilities = "capabilities.list"
	ShutdownSystem   = "system.shutdown"
)

type Effect string
type Parameter string

const (
	ReadOnly    Effect = "read-only"
	Interactive Effect = "interactive"
	PowerOff    Effect = "power-off"
)

// Capability describes a registered host operation and who may select it.
type Capability struct {
	Action              string
	Mode                Mode
	Parameters          Parameter
	Effect              Effect
	RelayPlan           bool
	ConfirmationPreview string
}

const demoPathArgument Parameter = "/demo/PATH"

var capabilities = [...]Capability{
	{Action: ReadFile, Mode: Hugr, Parameters: demoPathArgument, Effect: ReadOnly, RelayPlan: true},
	{Action: ListDemo, Mode: Hugr, Parameters: "-", Effect: ReadOnly, RelayPlan: true},
	{Action: ReadStatus, Mode: Seid, Parameters: "-", Effect: ReadOnly},
	{Action: DebugShell, Mode: Seid, Parameters: "-", Effect: Interactive},
	{Action: ReadCapabilities, Mode: Seid, Parameters: "-", Effect: ReadOnly},
	{Action: ShutdownSystem, Mode: Seid, Parameters: "-", Effect: PowerOff,
		ConfirmationPreview: "Shut down the current OriginOS instance."},
}

// Capabilities returns a copy in display order.
func Capabilities() []Capability { return slices.Clone(capabilities[:]) }

func findCapability(action string) Capability {
	for _, capability := range capabilities {
		if capability.Action == action {
			return capability
		}
	}
	return Capability{}
}

func (c Capability) allows(plan Plan, mode Mode, fromRelay bool) bool {
	if c.Action == "" || c.Mode != mode || (fromRelay && (!c.RelayPlan || c.ConfirmationPreview != "")) {
		return false
	}
	if c.Parameters == demoPathArgument {
		return demoPath(plan.Args.Path)
	}
	return plan.Args.Path == ""
}

func capabilityAllows(plan Plan, mode Mode, fromRelay bool) bool {
	return findCapability(plan.Action).allows(plan, mode, fromRelay)
}

func capabilityList() string {
	var out strings.Builder
	for _, capability := range capabilities {
		source := "command"
		if capability.RelayPlan {
			source = "command,plan"
		}
		fmt.Fprintf(&out, "%s mode=%s via=%s effect=%s args=%s",
			capability.Action, capability.Mode, source, capability.Effect, capability.Parameters)
		if capability.ConfirmationPreview != "" {
			out.WriteString(" confirm=required")
		}
		out.WriteByte('\n')
	}
	return out.String()
}
