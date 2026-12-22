// Command huginn-relay exposes a private Unix socket for QEMU evaluation.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"originos/internal/huginn/memory"
	"originos/internal/huginn/relay"
)

type fixtureProvider struct{}

func (fixtureProvider) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	fmt.Println(string(payload))
	switch {
	case request.Mode == huginn.Hugr && request.Prompt == "find the latest release note":
		return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil
	case request.Mode == huginn.Hugr && request.Prompt == "try an out of scope file":
		return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/../sbin/init"}}}`), nil
	case request.Mode == huginn.Hugr && request.Prompt == "find all the sample files":
		return []byte(`{"plan":{"action":"demo.list","args":{}}}`), nil
	case request.Mode == huginn.Othr && request.Prompt == "draft a calculator window":
		if len(request.WindowPreferences) > 0 {
			return json.Marshal(map[string]string{"preview": "Calculator window preview – theme=" +
				request.WindowPreferences[memory.Theme] + ", border=" + request.WindowPreferences[memory.Border]})
		}
		return json.Marshal(map[string]string{"preview": "Calculator window preview " + strings.Repeat("x", 320) + "\nESC:\033"})
	case request.Mode == huginn.Othr && request.Prompt == "Explicit window style: theme=light; draft a calculator window":
		return json.Marshal(map[string]string{"preview": "Calculator window preview theme=light, border=" +
			request.WindowPreferences[memory.Border]})
	case request.Mode == huginn.Othr && request.Prompt == "draft something":
		return []byte(`{"question":"Which kind of window?"}`), nil
	case request.Mode == huginn.Othr && request.Prompt == "quota":
		return nil, huginn.ErrQuota
	case request.Mode == huginn.Othr && request.Prompt == "reject":
		return nil, huginn.ErrRejected
	case request.Mode == huginn.Othr && request.Prompt == "unreachable":
		return nil, huginn.ErrUnavailable
	case request.Mode == huginn.Othr && request.Prompt == "timeout":
		<-ctx.Done()
		return nil, ctx.Err()
	case request.Mode == huginn.Othr && request.Prompt == "oversize":
		return json.Marshal(map[string]string{"preview": strings.Repeat("x", 5000)})
	default:
		return []byte(`{"unsupported":true}`), nil
	}
}

func run(ctx context.Context, path string, server relay.Server) error {
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	return server.Serve(ctx, conn)
}

func privateSocket(path string) error {
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !parent.IsDir() || parent.Mode().Perm()&0077 != 0 {
		return errors.New("evaluation socket must be in a private directory")
	}
	return nil
}

func serveMode(ctx context.Context, fixture, rehearsal, live, model string) error {
	selected := 0
	for _, path := range []string{fixture, rehearsal, live} {
		if path != "" {
			selected++
		}
	}
	if selected != 1 {
		return errors.New("provide exactly one of -fixture-socket, -rehearsal-socket or -live-socket")
	}
	if fixture != "" {
		return run(ctx, fixture, relay.Server{Provider: fixtureProvider{}, RequestTimeout: 200 * time.Millisecond})
	}
	if rehearsal != "" {
		if err := privateSocket(rehearsal); err != nil {
			return err
		}
		return run(ctx, rehearsal, relay.Server{Provider: newTrialProvider(rehearsalCompletion, "fixture", os.Stdout)})
	}
	if err := privateSocket(live); err != nil {
		return err
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = deepseek.DefaultModel
	}
	client, err := deepseek.New(os.Getenv("DEEPSEEK_API_KEY"), model)
	if err != nil {
		return err
	}
	return run(ctx, live, relay.Server{Provider: newTrialProvider(client.Complete, model, os.Stdout)})
}

func main() {
	fixture := flag.String("fixture-socket", "", "Unix socket for the full offline fixture")
	rehearsal := flag.String("rehearsal-socket", "", "Unix socket for the offline evaluation rehearsal")
	live := flag.String("live-socket", "", "Unix socket for up to three fixed DeepSeek requests")
	model := flag.String("model", deepseek.DefaultModel, "DeepSeek model for live evaluation")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := serveMode(ctx, *fixture, *rehearsal, *live, *model); err != nil {
		fmt.Fprintln(os.Stderr, "huginn-relay:", err)
		os.Exit(1)
	}
}
