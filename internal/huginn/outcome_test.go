package huginn

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestExecutionErrorRetainsPartialOutput(t *testing.T) {
	const partial = "first line\n"
	engine := Engine{Local: func(context.Context, Plan) (string, error) {
		return partial, io.ErrUnexpectedEOF
	}}
	result, err := engine.Run(t.Context(), "$h read /demo/release-note", false)
	var outcome *ExecutionError
	if result.Output != partial || !errors.Is(err, io.ErrUnexpectedEOF) || !errors.As(err, &outcome) ||
		outcome.Action != ReadFile || outcome.OutputBytes != len(partial) {
		t.Fatalf("partial result: %+v, %v", result, err)
	}
	if strings.Contains(outcome.Error(), "first line") {
		t.Fatalf("partial output was included in the diagnostic: %v", outcome)
	}
}

func TestConfirmedExecutionFailureUsesSameResult(t *testing.T) {
	engine := Engine{Local: func(context.Context, Plan) (string, error) {
		return "", io.ErrClosedPipe
	}}
	pending, err := engine.Run(t.Context(), "$s shutdown", false)
	if err != nil || pending.Confirmation == nil {
		t.Fatalf("preview: %+v, %v", pending, err)
	}
	result, err := pending.Confirmation.Decide(t.Context(), true)
	var outcome *ExecutionError
	if result.Output != "" || !errors.Is(err, io.ErrClosedPipe) || !errors.As(err, &outcome) ||
		outcome.Action != ShutdownSystem || outcome.OutputBytes != 0 {
		t.Fatalf("confirmed result: %+v, %v", result, err)
	}
}
