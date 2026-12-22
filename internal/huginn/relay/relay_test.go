package relay

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/memory"
)

type providerFunc func(context.Context, huginn.CloudRequest) ([]byte, error)

func (f providerFunc) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	return f(ctx, request)
}

func pipeSession(t *testing.T, server Server) (net.Conn, <-chan error) {
	t.Helper()
	guest, host := net.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- server.Serve(ctx, host) }()
	t.Cleanup(func() { guest.Close() })
	t.Cleanup(func() { cancel() })
	return guest, ended
}

func TestEngineOverRelay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-note")
	if err := os.WriteFile(path, []byte("Current file contents"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := memory.Open(filepath.Join(t.TempDir(), "preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Remember(memory.Scope{Kind: memory.Global}, memory.Theme, "muted dark",
		memory.ExplicitlyRemembered); err != nil {
		t.Fatal(err)
	}
	conn, ended := pipeSession(t, Server{Provider: providerFunc(func(_ context.Context, req huginn.CloudRequest) ([]byte, error) {
		switch {
		case req.Mode == huginn.Hugr && req.Prompt == "Find the current release note." && len(req.WindowPreferences) == 0:
			return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil
		case req.Mode == huginn.Othr && req.Prompt == "draft a calculator window" &&
			len(req.WindowPreferences) == 1 && req.WindowPreferences[memory.Theme] == "muted dark":
			return []byte(`{"preview":"A calculator with a muted dark theme."}`), nil
		default:
			return nil, fmt.Errorf("unexpected provider request: %+v", req)
		}
	})})
	client := NewClient(conn)
	engine := huginn.Engine{
		Cloud: client, WindowMemory: store,
		Local: func(_ context.Context, plan huginn.Plan) (string, error) {
			if plan.Action != huginn.ReadFile || plan.Args.Path != "/demo/release-note" {
				return "", fmt.Errorf("unexpected local plan: %+v", plan)
			}
			data, err := os.ReadFile(path)
			return string(data), err
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := engine.Run(ctx, "$hugr Find the current release note.", true)
	if err != nil || got.Status != "" || got.Output != "Current file contents" {
		t.Fatalf("local execution after relay: %+v, %v", got, err)
	}
	window, err := engine.RunWindow(ctx, "$o draft a calculator window", huginn.WindowOptions{
		AllowCloud: true, ApprovedPreferences: map[memory.Field]string{memory.Theme: "muted dark"},
	})
	if err != nil || window.Status != "" || window.Preview != "A calculator with a muted dark theme." || window.Output != "" {
		t.Fatalf("window preview after relay: %+v, %v", window, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("clean session close: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("host did not exit on clean guest disconnect")
	}
}

func TestRelayStatusAndSessionRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conn, _ := pipeSession(t, Server{
		RequestTimeout: 100 * time.Millisecond,
		Provider: providerFunc(func(ctx context.Context, req huginn.CloudRequest) ([]byte, error) {
			switch req.Prompt {
			case "quota":
				return nil, fmt.Errorf("private diagnostic: %w", huginn.ErrQuota)
			case "offline":
				return nil, huginn.ErrUnavailable
			case "denied":
				return nil, huginn.ErrRejected
			case "malformed":
				return []byte("not JSON"), nil
			case "timeout":
				<-ctx.Done()
				return []byte(`{"preview":"late"}`), nil
			case "retry":
				return []byte(`{"preview":"recovered"}`), nil
			default:
				return nil, errors.New("unexpected request")
			}
		}),
	})
	if err := writeFrame(conn, requestFrame, []byte(`{"mode":"othr","prompt":"retry","unexpected":true}`)); err != nil {
		t.Fatal(err)
	}
	kind, payload, err := readFrame(conn)
	if err != nil || kind != invalidFrame || len(payload) != 0 {
		t.Fatalf("invalid request: kind=%d payload=%s err=%v", kind, payload, err)
	}
	engine := huginn.Engine{Cloud: NewClient(conn)}
	for _, tc := range []struct {
		prompt string
		status huginn.Status
	}{
		{"quota", huginn.BLINDR}, {"offline", huginn.BLINDR}, {"denied", huginn.DUMBR},
		{"malformed", huginn.DUMBR}, {"timeout", huginn.BLINDR}, {"retry", ""},
	} {
		result, err := engine.Run(ctx, "$o "+tc.prompt, true)
		if err != nil || result.Status != tc.status || strings.Contains(result.Message, "private diagnostic") {
			t.Fatalf("%s: %+v, %v", tc.prompt, result, err)
		}
		if tc.prompt == "retry" && result.Preview != "recovered" {
			t.Fatalf("session failed to recover: %+v", result)
		}
	}
}

func TestRelaySerializesConcurrentRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conn, _ := pipeSession(t, Server{Provider: providerFunc(func(_ context.Context, req huginn.CloudRequest) ([]byte, error) {
		return json.Marshal(map[string]string{"preview": req.Prompt})
	})})
	client := NewClient(conn)
	var group sync.WaitGroup
	for i := range 12 {
		group.Go(func() {
			prompt := fmt.Sprintf("draft %d", i)
			data, err := client.Reply(ctx, huginn.CloudRequest{Mode: huginn.Othr, Prompt: prompt})
			want := fmt.Sprintf(`{"preview":%q}`, prompt)
			if err != nil || string(data) != want {
				t.Errorf("%s: data=%s err=%v", prompt, data, err)
			}
		})
	}
	group.Wait()
}

func TestRelayCancellationClosesStream(t *testing.T) {
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn, ended := pipeSession(t, Server{Provider: providerFunc(func(ctx context.Context, _ huginn.CloudRequest) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}), RequestTimeout: 200 * time.Millisecond})
	client := NewClient(conn)
	request := huginn.CloudRequest{Mode: huginn.Othr, Prompt: "slow draft"}
	done := make(chan error, 1)
	go func() {
		_, err := client.Reply(ctx, request)
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("guest cancel returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled exchange did not exit")
	}
	if _, err := client.Reply(t.Context(), request); !errors.Is(err, huginn.ErrUnavailable) {
		t.Fatalf("canceled stream was reused: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("host did not exit after provider deadline and disconnect")
	}
}

func TestServerRejectsBrokenHeaderBeforeDispatch(t *testing.T) {
	conn, ended := pipeSession(t, Server{Provider: providerFunc(func(context.Context, huginn.CloudRequest) ([]byte, error) {
		t.Error("invalid frame reached provider")
		return nil, nil
	})})
	header := binary.BigEndian.AppendUint32([]byte{Version, byte(requestFrame)}, MaxRequestFrame+1)
	if _, err := conn.Write(header); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if !errors.Is(err, ErrProtocol) {
			t.Fatalf("invalid header returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("oversize frame was not rejected from its header")
	}
}
