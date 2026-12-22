package huginn

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLocalShutdownPreviewAndCancellation(t *testing.T) {
	engine := Engine{
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			t.Fatal("local shutdown contacted the provider")
			return nil, nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("shutdown executed without a positive confirmation")
			return "", nil
		},
	}
	result, err := engine.Run(t.Context(), "$s shutdown", true)
	if err != nil || result.Status != "" || result.Mode != Seid ||
		result.Preview != "Shut down the current OriginOS instance." || result.Confirmation == nil {
		t.Fatalf("preview: %+v, %v", result, err)
	}
	cancelled, err := result.Confirmation.Decide(t.Context(), false)
	if err != nil || cancelled.Status != "" || cancelled.Message != "Operation cancelled." {
		t.Fatalf("cancelled: %+v, %v", cancelled, err)
	}
	again, err := result.Confirmation.Decide(t.Context(), true)
	if err != nil || again.Status != DEYFTH {
		t.Fatalf("cancelled confirmation was replayable: %+v, %v", again, err)
	}
	catalog, err := engine.Run(t.Context(), "$s capabilities", false)
	if err != nil || !strings.Contains(catalog.Output,
		"system.shutdown mode=seid via=command effect=power-off args=- confirm=required\n") {
		t.Fatalf("capabilities: %+v, %v", catalog, err)
	}
}

func TestLocalShutdownConfirmationAtMostOnce(t *testing.T) {
	var invoked atomic.Int32
	engine := Engine{Local: func(_ context.Context, plan Plan) (string, error) {
		if plan != (Plan{Action: ShutdownSystem}) {
			t.Errorf("unexpected confirmed operation: %+v", plan)
		}
		invoked.Add(1)
		return "shutdown requested", nil
	}}
	result, err := engine.Run(t.Context(), "$seid shutdown", false)
	if err != nil || result.Confirmation == nil {
		t.Fatalf("preview: %+v, %v", result, err)
	}
	copyOfConfirmation := *result.Confirmation
	var group sync.WaitGroup
	for _, pending := range []*Confirmation{result.Confirmation, &copyOfConfirmation} {
		group.Go(func() {
			outcome, err := pending.Decide(t.Context(), true)
			if err != nil || (outcome.Status != DEYFTH && outcome.Output != "shutdown requested") {
				t.Errorf("decision: %+v, %v", outcome, err)
			}
		})
	}
	group.Wait()
	if invoked.Load() != 1 {
		t.Fatalf("executor called %d times", invoked.Load())
	}
}

func TestShutdownStaleContextAndRelayDenial(t *testing.T) {
	engine := Engine{
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			return []byte(`{"plan":{"action":"system.shutdown","args":{}}}`), nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("stale confirmation or relay plan reached executor")
			return "", nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	pending, err := engine.Run(ctx, "$s shutdown", false)
	cancel()
	if err != nil || pending.Confirmation == nil {
		t.Fatalf("preview: %+v, %v", pending, err)
	}
	if _, err := pending.Confirmation.Decide(t.Context(), true); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired initiating context: %v", err)
	}
	result, err := engine.Run(t.Context(), "$h shut down", true)
	if err != nil || result.Status != DUMBR || result.Confirmation != nil {
		t.Fatalf("relay attempt: %+v, %v", result, err)
	}
}
