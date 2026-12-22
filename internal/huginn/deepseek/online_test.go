package deepseek

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"originos/internal/huginn"
)

func TestWindowPresetInstructionsUseSharedEligibility(t *testing.T) {
	simple := huginn.CloudRequest{Mode: huginn.Othr, Prompt: "draft a cal window now"}
	extra := huginn.CloudRequest{Mode: huginn.Othr, Prompt: "draft a calculator with a history of each operation"}
	if got := windowPresetInstructions(simple); !strings.Contains(got, `{"window":{"kind":"calculator"}}`) {
		t.Fatalf("eligible preset missing: %s", got)
	}
	if got := windowPresetInstructions(extra); strings.Contains(got, `"kind"`) || !strings.Contains(got, "Do not return a window object") {
		t.Fatalf("ineligible preset advertised: %s", got)
	}
}

func TestInteractiveGenerationLimitAsksForNarrowerTask(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"usage":{"total_tokens":100},"choices":[{"finish_reason":"length","message":{"content":"unfinished JSON"}}]}`)
	})
	client.interactive = true
	reply, usage, err := client.Complete(t.Context(), huginn.CloudRequest{Mode: huginn.Othr, Prompt: "draft a timer"})
	if err != nil || usage == nil || usage.TotalTokens != 100 || !strings.Contains(string(reply), "response limit") {
		t.Fatalf("truncated generation: reply=%s, usage=%+v, err=%v", reply, usage, err)
	}
}
