package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
)

func TestFixtureRunDoesNotReadCredential(t *testing.T) {
	var output bytes.Buffer
	err := run(t.Context(), nil, &output, io.Discard, func(string) string {
		t.Fatal("fixture must not read credentials")
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Backend != "fixture" || result.Total != 6 || result.Matched != 6 ||
		result.ProviderCalls != 3 || result.Usage != nil || result.MedianMS == nil || result.P95MS == nil {
		t.Fatalf("unexpected evaluation report: %+v", result)
	}
}

func TestLiveRequiresCredential(t *testing.T) {
	err := run(t.Context(), []string{"-live"}, io.Discard, io.Discard, func(name string) string {
		if name != "DEEPSEEK_API_KEY" {
			t.Fatalf("unexpected credential lookup: %s", name)
		}
		return ""
	})
	if err == nil || !strings.Contains(err.Error(), "DEEPSEEK_API_KEY") {
		t.Fatalf("expected actionable credential error, got %v", err)
	}
}

func TestEvaluationRecordsUsageAndMismatches(t *testing.T) {
	result := report{}
	err := evaluate(t.Context(), &result, func(ctx context.Context, request huginn.CloudRequest) ([]byte, *deepseek.Usage, error) {
		usage := &deepseek.Usage{PromptTokens: 10, CompletionTokens: 2, CacheMissTokens: 10, TotalTokens: 12}
		if request.Prompt == windowPrompt {
			// A valid preview can still fail the intended style check.
			return []byte(`{"preview":"A calculator with a white theme."}`), usage, nil
		}
		data, _, err := fixtureCompletion(ctx, request)
		return data, usage, err
	})
	if err != nil || result.Matched != 5 || result.Total != 6 || result.ProviderCalls != 3 ||
		result.Usage == nil || *result.Usage != (deepseek.Usage{PromptTokens: 30, CompletionTokens: 6, CacheMissTokens: 30, TotalTokens: 36}) {
		t.Fatalf("usage and mismatches: %+v, %v", result, err)
	}
	if last := result.Cases[5]; last.Passed || last.Usage == nil {
		t.Fatalf("window style mismatch lost from report: %+v", last)
	}
}
