package relay

import (
	"context"
	"strings"
	"testing"

	"originos/internal/huginn"
)

func TestRelayEnforcesWindowPresetCoverage(t *testing.T) {
	response := []byte(`{"window":{"kind":"calculator"}}`)
	server := Server{Provider: providerFunc(func(context.Context, huginn.CloudRequest) ([]byte, error) {
		return response, nil
	})}
	kind, reply := server.handle(t.Context(), []byte(`{"mode":"othr","prompt":"draft a calculator with operation history"}`))
	if kind != resultFrame || !strings.HasPrefix(string(reply), `{"question":`) {
		t.Fatalf("relay sent a partial preset: kind=%v, reply=%s", kind, reply)
	}
	kind, reply = server.handle(t.Context(), []byte(`{"mode":"othr","prompt":"draft a cal window now"}`))
	if kind != resultFrame || string(reply) != string(response) {
		t.Fatalf("relay changed a fitting preset: kind=%v, reply=%s", kind, reply)
	}
	response = []byte(`{"window":{"kind":"timer"}}`)
	kind, reply = server.handle(t.Context(), []byte(`{"mode":"othr","prompt":"open a timer"}`))
	if kind != invalidFrame || reply != nil {
		t.Fatalf("relay sent an unknown preset: kind=%v, reply=%s", kind, reply)
	}
}
