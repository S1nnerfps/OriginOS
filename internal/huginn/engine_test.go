package huginn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type providerFunc func(context.Context, CloudRequest) ([]byte, error)

func (f providerFunc) Reply(ctx context.Context, request CloudRequest) ([]byte, error) {
	return f(ctx, request)
}

func TestSharedProviderAndRealFile(t *testing.T) {
	demo := t.TempDir()
	path := filepath.Join(demo, "release-note")
	writeNote := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeNote("First release.\n")
	var requests []CloudRequest
	var plans []Plan
	engine := Engine{
		Cloud: providerFunc(func(_ context.Context, req CloudRequest) ([]byte, error) {
			requests = append(requests, req)
			if req.Mode == Hugr {
				return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil
			}
			return []byte(`{"preview":"calculator window draft"}`), nil
		}),
		Local: func(_ context.Context, plan Plan) (string, error) {
			plans = append(plans, plan)
			if plan.Action != ReadFile || plan.Args.Path != "/demo/release-note" {
				t.Fatalf("unexpected local plan: %+v", plan)
			}
			data, err := os.ReadFile(path)
			return string(data), err
		},
	}

	cases := []struct {
		line string
		want Result
	}{
		{"$h show the release note", Result{Mode: Hugr, Output: "First release.\n"}},
		{"$hugr read /demo/release-note", Result{Mode: Hugr, Output: "First release.\n"}},
		{"$h find the latest release note", Result{Mode: Hugr, Output: "Updated on disk.\n"}},
		{"$othr draft a calculator window", Result{Mode: Othr, Preview: "calculator window draft"}},
	}
	for i, tc := range cases {
		if i == 2 {
			writeNote("Updated on disk.\n")
		}
		got, err := engine.Run(t.Context(), tc.line, i >= 2)
		if err != nil || got != tc.want {
			t.Fatalf("%q: got %+v, %v, want %+v", tc.line, got, err, tc.want)
		}
	}
	want := []CloudRequest{
		{Mode: Hugr, Prompt: "find the latest release note"},
		{Mode: Othr, Prompt: "draft a calculator window"},
	}
	if !reflect.DeepEqual(requests, want) || len(plans) != 3 {
		t.Fatalf("unexpected provider requests or local executions: %+v / %+v", requests, plans)
	}
}

func TestLocalRouteAndCloudPermission(t *testing.T) {
	engine := Engine{
		Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
			t.Fatal("must not contact provider")
			return nil, nil
		}),
		Local: func(_ context.Context, plan Plan) (string, error) { return plan.Action, nil },
	}
	for _, tc := range []struct {
		line    string
		mode    Mode
		status  Status
		output  string
		allowed bool
	}{
		{"$s status", Seid, "", ReadStatus, true},
		{"$seid debug shell", Seid, "", DebugShell, true},
		{"$h list demo files", Hugr, "", ListDemo, true},
		{"status", "", ERGI, "", true},
		{"$hshow file", "", ERGI, "", true},
		{"$s generate a window", Seid, ERGI, "", true},
		{"$o draft a window", Othr, ERGI, "", false},
		{"$h find the newest note", Hugr, ERGI, "", false},
		{"$o", Othr, DEYFTH, "", true},
		{"$h read", Hugr, DEYFTH, "", true},
		{"$h show the note", Hugr, DEYFTH, "", true},
		{"$h show /demo/../sbin/init", Hugr, DUMBR, "", true},
		{"$h read /demo//release-note", Hugr, DUMBR, "", true},
		{"$h read /demoevil/release-note", Hugr, DUMBR, "", true},
		{"$h read relative", Hugr, DUMBR, "", true},
		{"$o " + strings.Repeat("x", MaxRequestBytes), "", DUMBR, "", true},
	} {
		t.Run(tc.line[:min(len(tc.line), 50)], func(t *testing.T) {
			got, err := engine.Run(t.Context(), tc.line, tc.allowed)
			if err != nil || got.Mode != tc.mode || got.Status != tc.status || got.Output != tc.output {
				t.Fatalf("unexpected result: %+v, %v", got, err)
			}
		})
	}
	for _, line := range []string{"$o draft a window", "$s status"} {
		got, err := (Engine{}).Run(t.Context(), line, true)
		if err != nil || got.Status != ERGI {
			t.Fatalf("unconfigured engine: %+v, %v", got, err)
		}
	}
}

func TestProviderReplies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		line   string
		reply  string
		err    error
		status Status
	}{
		{name: "unreachable", err: fmt.Errorf("request failed: %w", ErrUnavailable), status: BLINDR},
		{name: "quota", err: ErrQuota, status: BLINDR},
		{name: "timeout", err: context.DeadlineExceeded, status: BLINDR},
		{name: "refusal", err: ErrRejected, status: DUMBR},
		{name: "unexpected error", err: errors.New("provider response failed"), status: DUMBR},
		{name: "ambiguity", reply: `{"question":"Which file should I read?"}`, status: DEYFTH},
		{name: "unsupported intent", reply: `{"unsupported":true}`, status: ERGI},
		{name: "conflicting unsupported intent", reply: `{"unsupported":true,"plan":{"action":"demo.list"}}`, status: DUMBR},
		{name: "whitespace clarification", reply: `{"question":"  "}`, status: DUMBR},
		{name: "out of scope", reply: `{"plan":{"action":"file.read","args":{"path":"/demo/../other"}}}`, status: DUMBR},
		{name: "unregistered tool", reply: `{"plan":{"action":"file.write","args":{"path":"/demo/a"}}}`, status: DUMBR},
		{name: "cloud debug shell", reply: `{"plan":{"action":"debug.shell","args":{}}}`, status: DUMBR},
		{name: "unexpected argument", reply: `{"plan":{"action":"demo.list","args":{"path":"/demo/a"}}}`, status: DUMBR},
		{name: "change intent", reply: `{"preview":"draft instead of reading"}`, status: DUMBR},
		{name: "execute generation", line: "$o draft a window", reply: `{"plan":{"action":"demo.list","args":{}}}`, status: DUMBR},
		{name: "blank preview", line: "$o draft a window", reply: `{"preview":""}`, status: DUMBR},
		{name: "combined reply", reply: `{"plan":{"action":"demo.list"},"question":"Which directory?"}`, status: DUMBR},
		{name: "extra field", reply: `{"plan":{"action":"demo.list","args":{"flags":"--all"}}}`, status: DUMBR},
		{name: "trailing JSON", reply: `{"plan":{"action":"demo.list"}}{}`, status: DUMBR},
		{name: "empty", reply: " ", status: DUMBR},
		{name: "oversize", reply: `{"question":"` + strings.Repeat("x", MaxReplyBytes) + `"}`, status: DUMBR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := Engine{
				Cloud: providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
					return []byte(tc.reply), tc.err
				}),
				Local: func(context.Context, Plan) (string, error) {
					t.Fatal("must not execute an invalid or incomplete reply")
					return "", nil
				},
			}
			line := tc.line
			if line == "" {
				line = "$h find the saved note"
			}
			got, err := engine.Run(t.Context(), line, true)
			if err != nil || got.Status != tc.status || got.Message == "" || got.Output != "" || got.Preview != "" {
				t.Fatalf("unexpected result: %+v, %v", got, err)
			}
		})
	}
}

func TestProviderDeadlineAndCancellation(t *testing.T) {
	engine := Engine{
		CloudTimeout: time.Millisecond,
		Cloud: providerFunc(func(ctx context.Context, _ CloudRequest) ([]byte, error) {
			<-ctx.Done()
			return []byte(`{"plan":{"action":"demo.list"}}`), nil
		}),
		Local: func(context.Context, Plan) (string, error) {
			t.Fatal("must not execute a late reply")
			return "", nil
		},
	}
	got, err := engine.Run(t.Context(), "$h find my notes", true)
	if err != nil || got.Status != BLINDR {
		t.Fatalf("deadline: %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	engine.Cloud = providerFunc(func(context.Context, CloudRequest) ([]byte, error) {
		cancel()
		return []byte(`{"plan":{"action":"demo.list"}}`), nil
	})
	for _, line := range []string{"$h find my notes", "$s status"} {
		if _, err := engine.Run(ctx, line, true); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
	}
}

func TestLocalExecutorErrorPropagates(t *testing.T) {
	engine := Engine{Local: func(context.Context, Plan) (string, error) {
		return "partial", os.ErrNotExist
	}}
	got, err := engine.Run(t.Context(), "$h read /demo/missing", false)
	if !errors.Is(err, os.ErrNotExist) || got.Output != "partial" {
		t.Fatalf("executor result: %+v, %v", got, err)
	}
}
