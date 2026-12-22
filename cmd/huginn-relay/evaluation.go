package main

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"originos/internal/huginn/evalset"
)

type completion func(context.Context, huginn.CloudRequest) ([]byte, *deepseek.Usage, error)

type trialSample struct {
	Case      string          `json:"case"`
	Model     string          `json:"model"`
	ElapsedMS float64         `json:"elapsed_ms"`
	Usage     *deepseek.Usage `json:"usage,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// The server owns this provider for one serial relay session. Each synthetic
// case consumes its slot before the call, including on timeout or failure.
type trialProvider struct {
	complete completion
	model    string
	log      *json.Encoder
	used     map[string]bool
}

func newTrialProvider(complete completion, model string, output io.Writer) *trialProvider {
	return &trialProvider{
		complete: complete, model: model, log: json.NewEncoder(output), used: make(map[string]bool),
	}
}

func (p *trialProvider) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	label := evalset.Case(request)
	if label == "" || p.used[label] {
		return nil, huginn.ErrRejected
	}
	p.used[label] = true
	start := time.Now()
	data, usage, err := p.complete(ctx, request)
	sample := trialSample{
		Case: label, Model: p.model, Usage: usage, ElapsedMS: float64(time.Since(start)) / float64(time.Millisecond),
	}
	if err != nil {
		// The completion adapter provides bounded diagnostic codes without
		// response text or credentials.
		sample.Error = err.Error()
	}
	if logErr := p.log.Encode(sample); logErr != nil {
		return nil, logErr
	}
	return data, err
}

func rehearsalCompletion(_ context.Context, request huginn.CloudRequest) ([]byte, *deepseek.Usage, error) {
	switch evalset.Case(request) {
	case "planned_file":
		return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil, nil
	case "unsupported_intent":
		return []byte(`{"unsupported":true}`), nil, nil
	case "window_with_preference":
		return []byte(`{"preview":"Calculator window with muted dark styling."}`), nil, nil
	default:
		return nil, nil, huginn.ErrRejected
	}
}
