package deepseek

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/relay"
)

// The QEMU probe opts into this fixture through a private Unix socket. The
// production client talks only to the loopback HTTP server used by testClient.
func TestQEMUProviderFailureFixture(t *testing.T) {
	socket := os.Getenv("ORIGIN_TEST_PROVIDER_SOCKET")
	if socket == "" {
		t.Skip("run through scripts/huginn_fault_probe.py")
	}
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" ||
			r.Header.Get("Authorization") != "Bearer fixture-key" ||
			json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 {
			t.Error("unexpected HTTP request from the DeepSeek client")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input huginn.CloudRequest
		if err := json.Unmarshal([]byte(request.Messages[1].Content), &input); err != nil ||
			len(input.WindowPreferences) != 0 {
			t.Error("unexpected request body or persisted preferences")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Println("provider case:", input.Mode, input.Prompt)
		switch input.Prompt {
		case "quota":
			w.WriteHeader(http.StatusTooManyRequests)
		case "reject":
			w.WriteHeader(http.StatusUnauthorized)
		case "offline":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "timeout":
			<-r.Context().Done()
		case "invalid":
			fmt.Fprint(w, "{}")
		case "recover plan":
			if input.Mode != huginn.Hugr {
				t.Error("recovery request used the wrong command type")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			content := `{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`
			fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, content)
		default:
			t.Errorf("unexpected QEMU case %q", input.Prompt)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	server := relay.Server{Provider: client, RequestTimeout: 500 * time.Millisecond}
	if err := server.Serve(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
}
