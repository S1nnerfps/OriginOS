package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"originos/internal/huginn"
	"originos/internal/huginn/memory"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := New("fixture-key", "")
	if err != nil {
		t.Fatal(err)
	}
	client.endpoint = server.URL + "/chat/completions"
	return client
}

func TestCompletionContract(t *testing.T) {
	const content = `{"preview":"A calculator with a muted dark theme."}`
	client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/chat/completions" ||
			req.Header.Get("Authorization") != "Bearer fixture-key" || req.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected API request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var payload chatRequest
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Model != DefaultModel || payload.ResponseFormat.Type != "json_object" ||
			payload.Thinking.Type != "disabled" || payload.MaxTokens != MaxOutputTokens ||
			len(payload.Messages) != 2 {
			t.Errorf("unexpected completion parameters: %+v", payload)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Messages[0].Role != "system" || !strings.Contains(payload.Messages[0].Content, "one JSON object") ||
			payload.Messages[1].Role != "user" ||
			payload.Messages[1].Content != `{"mode":"othr","prompt":"draft a calculator window","window_preferences":{"theme":"muted dark"}}` {
			t.Errorf("unexpected messages: %+v", payload.Messages)
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}],"usage":{"prompt_tokens":45,"completion_tokens":15,"prompt_cache_hit_tokens":10,"prompt_cache_miss_tokens":35,"total_tokens":60}}`, content)
	})
	request := huginn.CloudRequest{
		Mode: huginn.Othr, Prompt: "draft a calculator window",
		WindowPreferences: map[memory.Field]string{memory.Theme: "muted dark"},
	}
	data, usage, err := client.Complete(t.Context(), request)
	if err != nil || string(data) != content || usage == nil ||
		*usage != (Usage{PromptTokens: 45, CompletionTokens: 15, CacheHitTokens: 10, CacheMissTokens: 35, TotalTokens: 60}) {
		t.Fatalf("completion: content=%q usage=%+v err=%v", data, usage, err)
	}
}

func TestHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{
		{400, huginn.ErrRejected},
		{401, huginn.ErrRejected},
		{402, huginn.ErrQuota},
		{408, huginn.ErrUnavailable},
		{422, huginn.ErrRejected},
		{429, huginn.ErrQuota},
		{500, huginn.ErrUnavailable},
		{503, huginn.ErrUnavailable},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				fmt.Fprint(w, "untrusted diagnostic from the provider")
			})
			data, err := client.Reply(t.Context(), huginn.CloudRequest{Mode: huginn.Hugr, Prompt: "Find the release note."})
			if data != nil || !errors.Is(err, tc.want) || strings.Contains(err.Error(), "untrusted diagnostic") {
				t.Fatalf("HTTP %d: data=%q err=%v", tc.code, data, err)
			}
		})
	}
}

func TestUnusableCompletions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason string
		body   string
		want   error
	}{
		{"filtered", "content_filter", "", huginn.ErrRejected},
		{"shortage", "insufficient_system_resource", "", huginn.ErrUnavailable},
		{"truncated", "length", `{"preview":"fragment"`, nil},
		{"blank", "stop", "   ", nil},
		{"array", "stop", "[]", nil},
		{"malformed", "stop", `{"preview":`, nil},
		{"too large", "stop", `{"preview":"` + strings.Repeat("a", huginn.MaxReplyBytes) + `"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"choices":[{"finish_reason":%q,"message":{"content":%q}}],"usage":{"total_tokens":11}}`, tc.reason, tc.body)
			})
			data, usage, err := client.Complete(t.Context(), huginn.CloudRequest{Mode: huginn.Othr, Prompt: "Draft a calculator."})
			if data != nil || err == nil || usage == nil || usage.TotalTokens != 11 ||
				(tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("unusable completion: data=%q usage=%+v err=%v", data, usage, err)
			}
		})
	}
}

func TestCancellationAndRedirect(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/redirected" {
			t.Error("credentialed request followed a redirect")
		}
		http.Redirect(w, req, "/redirected", http.StatusTemporaryRedirect)
	})
	request := huginn.CloudRequest{Mode: huginn.Hugr, Prompt: "Find the release note."}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Reply(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
	if _, err := client.Reply(t.Context(), request); !errors.Is(err, huginn.ErrRejected) {
		t.Fatalf("redirect: %v", err)
	}
}

func TestProgramBudgetAndTruncation(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body chatRequest
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.MaxTokens != ProgramTokens || body.Messages[0].Content != programInstructions {
			t.Error("wrong program contract")
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}],"usage":{"completion_tokens":12288}}`)
	})
	client.interactive = true
	data, u, err := client.CompleteProgram(t.Context(), huginn.CloudRequest{Mode: huginn.Othr}, Conversation{})
	if data != nil || !errors.Is(err, ErrTruncated) || u == nil || u.CompletionTokens != ProgramTokens {
		t.Fatal("truncation not rejected", err)
	}
	if _, _, err = client.CompleteProgram(t.Context(), huginn.CloudRequest{Mode: huginn.Hugr}, Conversation{}); !errors.Is(err, huginn.ErrRejected) {
		t.Fatal("mode leaked")
	}
}

func TestSourceUnicode(t *testing.T) {
	for _, s := range []string{`"中🚀"`, `"\ud83d\ude80"`, `"\\ud800"`, `"\\xE4"`, `"\ufffd"`} {
		if !validUnicode([]byte(s)) {
			t.Error(s)
		}
	}
	for _, s := range []string{`"\ud800"`, `"\udfff"`, `"\ud800\u0041"`, "\"\xff\""} {
		if validUnicode([]byte(s)) {
			t.Error("lossy input accepted")
		}
	}
}
