// Package huginn routes requests on the host independently of guest transport.
package huginn

import (
	"context"
	"errors"
	"strings"
	"time"

	"originos/internal/huginn/memory"
)

type Mode string

const (
	Hugr Mode = "hugr"
	Othr Mode = "othr"
	Seid Mode = "seid"
)

type Status string

const (
	ERGI   Status = "ERGI"
	BLINDR Status = "BLINDR"
	DUMBR  Status = "DUMBR"
	DEYFTH Status = "DEYFTH"
)

const (
	ReadFile   = "file.read"
	ListDemo   = "demo.list"
	ReadStatus = "system.status"
	DebugShell = "debug.shell"

	MaxRequestBytes = 4096
	MaxReplyBytes   = 64 * 1024
)

// These errors let the provider report a failure without choosing a Huginn status.
var (
	ErrUnavailable = errors.New("provider unavailable")
	ErrQuota       = errors.New("provider quota exhausted")
	ErrRejected    = errors.New("provider rejected request")
)

type CloudRequest struct {
	Mode              Mode                    `json:"mode"`
	Prompt            string                  `json:"prompt"`
	WindowPreferences map[memory.Field]string `json:"window_preferences,omitempty"`
}

// Provider returns one JSON object containing a plan, preview, window draft, question, or unsupported flag.
// Implementations should honor ctx and enforce MaxReplyBytes when reading responses.
type Provider interface {
	Reply(ctx context.Context, request CloudRequest) ([]byte, error)
}

type Arguments struct {
	Path string `json:"path,omitempty"`
}

type Plan struct {
	Action string    `json:"action"`
	Args   Arguments `json:"args"`
}

// Executor runs a validated operation in a trusted local environment.
type Executor func(context.Context, Plan) (string, error)

type Result struct {
	Mode         Mode
	Status       Status
	Message      string
	Output       string // Actual local executor output.
	Preview      string // Generated data or a description of a pending operation.
	Window       *WindowDraft
	Confirmation *Confirmation
}

type Engine struct {
	Cloud        Provider
	Local        Executor
	WindowMemory *memory.Store
	CloudTimeout time.Duration // Defaults to 10 seconds when unset.
}

// Run accepts a command and the caller's authorization to send this request to
// the provider. Local rules take priority. Cancellation and executor errors
// are returned as Go errors.
func (e Engine) Run(ctx context.Context, line string, allowCloud bool) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	request, result := commandRequest(line)
	if result.Status != "" {
		return result, nil
	}
	plan, status, message := localRoute(request.Mode, request.Prompt)
	if status != "" {
		result.Status, result.Message = status, message
		return result, nil
	}
	if plan.Action != "" {
		return e.execute(ctx, result, plan, false)
	}
	return e.runCloud(ctx, request, allowCloud)
}

func commandRequest(line string) (CloudRequest, Result) {
	if len(line) > MaxRequestBytes {
		return CloudRequest{}, Result{Status: DUMBR, Message: "Command exceeds the input limit."}
	}
	line = strings.TrimSpace(line)
	end := strings.IndexAny(line, " \t")
	prefix, prompt := line, ""
	if end >= 0 {
		prefix, prompt = line[:end], strings.TrimSpace(line[end:])
	}
	var mode Mode
	switch prefix {
	case "$h", "$hugr":
		mode = Hugr
	case "$s", "$seid":
		mode = Seid
	case "$o", "$othr":
		mode = Othr
	default:
		return CloudRequest{}, Result{Status: ERGI, Message: "Use a $h/$hugr, $s/$seid or $o/$othr prefix."}
	}
	if prompt == "" {
		return CloudRequest{}, Result{Mode: mode, Status: DEYFTH, Message: "Enter a command after the prefix."}
	}
	return CloudRequest{Mode: mode, Prompt: prompt}, Result{Mode: mode}
}

func localRoute(mode Mode, prompt string) (Plan, Status, string) {
	if mode == Othr {
		return Plan{}, "", ""
	}
	words := strings.Fields(prompt)
	command := strings.Join(words, " ")
	if mode == Seid {
		switch command {
		case "status":
			return Plan{Action: ReadStatus}, "", ""
		case "debug shell":
			return Plan{Action: DebugShell}, "", ""
		case "capabilities":
			return Plan{Action: ReadCapabilities}, "", ""
		case "shutdown":
			return Plan{Action: ShutdownSystem}, "", ""
		default:
			return Plan{}, ERGI, "Unsupported system command."
		}
	}
	if command == "list demo files" {
		return Plan{Action: ListDemo}, "", ""
	}
	if words[0] != "show" && words[0] != "read" {
		return Plan{}, "", ""
	}
	target := strings.Join(words[1:], " ")
	switch target {
	case "":
		return Plan{}, DEYFTH, "Enter a file path under /demo/."
	case "the note":
		return Plan{}, DEYFTH, "Which note? Choose /demo/release-note or /demo/design-note."
	case "the release note":
		target = "/demo/release-note"
	default:
		if len(words) > 2 && !strings.ContainsAny(words[1], "/\\") {
			// Descriptions without an explicit path can use the planner.
			return Plan{}, "", ""
		}
	}
	if !demoPath(target) {
		return Plan{}, DUMBR, "Use an absolute file path under /demo/."
	}
	return Plan{Action: ReadFile, Args: Arguments{Path: target}}, "", ""
}

// Recheck provenance even for a well-formed plan. The same operation may
// be allowed at the local prompt but forbidden when selected by a provider.
func (e Engine) execute(ctx context.Context, result Result, plan Plan, fromRelay bool) (Result, error) {
	if err := ctx.Err(); err != nil {
		return result, err
	}
	capability := findCapability(plan.Action)
	if !capability.allows(plan, result.Mode, fromRelay) {
		result.Status = DUMBR
		result.Message = "Plan does not match a supported operation, its command type or its parameters."
		return result, nil
	}
	if plan.Action == ReadCapabilities {
		result.Output = capabilityList()
		return result, nil
	}
	if e.Local == nil {
		result.Status = ERGI
		result.Message = "Local executor is unavailable."
		return result, nil
	}
	if capability.ConfirmationPreview != "" {
		result.Preview = capability.ConfirmationPreview
		result.Confirmation = newConfirmation(ctx, e.Local, plan, result.Mode)
		return result, nil
	}
	return executePlan(ctx, e.Local, plan, result)
}

func demoPath(path string) bool {
	relative, ok := strings.CutPrefix(path, "/demo/")
	if !ok || len(path) > 256 {
		return false
	}
	for part := range strings.SplitSeq(relative, "/") {
		if len(part) == 0 || len(part) > 27 || part == "." || part == ".." {
			return false
		}
		for _, c := range part {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}
