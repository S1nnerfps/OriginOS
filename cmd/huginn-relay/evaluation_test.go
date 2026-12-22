package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"originos/internal/huginn/evalset"
	"originos/internal/huginn/memory"
)

func TestTrialPermitsOnlyThreeRequests(t *testing.T) {
	read := huginn.CloudRequest{Mode: huginn.Hugr, Prompt: evalset.ReadPrompt}
	unsupported := huginn.CloudRequest{Mode: huginn.Hugr, Prompt: evalset.UnsupportedPrompt}
	window := huginn.CloudRequest{
		Mode: huginn.Othr, Prompt: evalset.WindowPrompt,
		WindowPreferences: map[memory.Field]string{memory.Theme: evalset.WindowTheme},
	}
	ctx := t.Context()
	var log bytes.Buffer
	var calls []string
	provider := newTrialProvider(func(ctx context.Context, request huginn.CloudRequest) ([]byte, *deepseek.Usage, error) {
		calls = append(calls, evalset.Case(request))
		if request.Prompt == evalset.ReadPrompt {
			return nil, nil, huginn.ErrUnavailable
		}
		data, _, err := rehearsalCompletion(ctx, request)
		return data, &deepseek.Usage{PromptTokens: 8, CompletionTokens: 3, TotalTokens: 11}, err
	}, "test-model", &log)

	if _, err := provider.Reply(ctx, read); !errors.Is(err, huginn.ErrUnavailable) {
		t.Fatalf("provider failure: %v", err)
	}
	for _, denied := range []huginn.CloudRequest{
		read,
		{Mode: huginn.Othr, Prompt: evalset.ReadPrompt},
		{Mode: huginn.Hugr, Prompt: "unlisted prompt"},
		{Mode: huginn.Othr, Prompt: evalset.WindowPrompt,
			WindowPreferences: map[memory.Field]string{memory.Theme: "private style"}},
		{Mode: huginn.Othr, Prompt: evalset.WindowPrompt},
	} {
		if _, err := provider.Reply(ctx, denied); !errors.Is(err, huginn.ErrRejected) {
			t.Fatalf("unexpected reply to %+v: %v", denied, err)
		}
	}
	for _, allowed := range []huginn.CloudRequest{unsupported, window} {
		if _, err := provider.Reply(ctx, allowed); err != nil {
			t.Fatalf("allowed reply: %v", err)
		}
		if _, err := provider.Reply(ctx, allowed); !errors.Is(err, huginn.ErrRejected) {
			t.Fatalf("repeated reply: %v", err)
		}
	}
	want := []string{"planned_file", "unsupported_intent", "window_with_preference"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("completion calls %v; want %v", calls, want)
	}
	decoder := json.NewDecoder(&log)
	for i, label := range want {
		var sample trialSample
		if err := decoder.Decode(&sample); err != nil || sample.Case != label ||
			sample.Model != "test-model" || sample.ElapsedMS < 0 {
			t.Fatalf("sample %d: %+v, %v", i, sample, err)
		}
		if i == 0 {
			if sample.Usage != nil || sample.Error == "" {
				t.Fatalf("missing failure observation: %+v", sample)
			}
		} else if sample.Usage == nil || sample.Usage.TotalTokens != 11 || sample.Error != "" {
			t.Fatalf("missing usage observation: %+v", sample)
		}
	}
	if err := decoder.Decode(new(trialSample)); err != io.EOF {
		t.Fatalf("unexpected trailing observation: %v", err)
	}
}

func TestLiveSocketRequiresPrivateDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "relay.sock")
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := privateSocket(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := privateSocket(path); err == nil {
		t.Fatal("accepted an evaluation socket in a shared directory")
	}
}
