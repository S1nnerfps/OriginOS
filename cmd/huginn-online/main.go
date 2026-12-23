// Command huginn-online connects one interactive QEMU session to DeepSeek.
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
	"sync"
	"syscall"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"originos/internal/huginn/generated"
	"originos/internal/huginn/intent"
	"originos/internal/huginn/memory"
	"originos/internal/huginn/relay"
)

const sessionLimit = 8

type sessionProvider struct {
	session       context.Context
	jobs          sync.WaitGroup
	busy          chan struct{}
	audit         sync.Mutex
	client        *deepseek.Client
	log           *json.Encoder
	count         int
	revision      int
	offline       bool
	draftPath     string
	window        *generated.Window
	currentWindow string
	recent        []deepseek.Turn
	draftError    bool
}

func (p *sessionProvider) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	p.draftError = false
	plan := intent.Parse(request)
	if plan.Object == intent.Clock {
		return p.deliver(request, generated.NewClock())
	}
	if reply, ok := p.local(request, plan); ok {
		return reply, nil
	}
	if p.offline {
		return p.fixture(request)
	}
	if p.count >= sessionLimit {
		return nil, huginn.ErrQuota
	}
	if plan.Object == intent.Program {
		return p.startProgram(request)
	}
	p.count++
	start := time.Now()
	reply, usage, err := p.client.CompleteInteractive(ctx, request, deepseek.Conversation{
		Recent: p.recent, Window: p.currentWindow,
	})
	if err == nil && request.Mode == huginn.Othr {
		reply, err = p.applyReply(request, plan, reply)
		if err == nil {
			reply, err = p.attachSnippet(reply)
		}
	}
	event := struct {
		Request       int             `json:"request"`
		Mode          huginn.Mode     `json:"mode"`
		MS            int64           `json:"elapsed_ms"`
		Usage         *deepseek.Usage `json:"usage,omitempty"`
		Error         string          `json:"error,omitempty"`
		DraftRejected bool            `json:"draft_rejected,omitempty"`
	}{Request: p.count, Mode: request.Mode, MS: time.Since(start).Milliseconds(), Usage: usage, DraftRejected: p.draftError}
	if err != nil {
		event.Error = err.Error()
	}
	if logErr := p.writeEvent(event); logErr != nil {
		return nil, logErr
	}
	return reply, err
}

func (p *sessionProvider) publish(window generated.Window) error {
	data, err := json.Marshal(window)
	if err != nil {
		return err
	}
	pending, err := os.CreateTemp(filepath.Dir(p.draftPath), "window-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(pending.Name())
	_, writeErr := pending.Write(data)
	if err := pending.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	if err := os.Rename(pending.Name(), p.draftPath); err != nil {
		return err
	}
	p.window = &window
	p.currentWindow = window.Title + " (OriginOS display browser page; numeric form, manual buttons only, no live data)"
	if window.Vector != nil {
		p.currentWindow = window.Title + " (OriginOS display; vector scene, no live data)"
		if window.Vector.Animated() {
			p.currentWindow = window.Title + " (OriginOS display; local vector animation, click to pause or resume)"
		}
	}
	if window.Clock != nil {
		p.currentWindow = window.Title + " (OriginOS display browser page; browser local time, analog and digital, configured for 1s ticks)"
	}
	return nil
}

func (p *sessionProvider) renameWindow(title string) error {
	if p.window == nil || !generated.ValidTitle(title) {
		return huginn.ErrRejected
	}
	window := *p.window
	window.Title = title
	return p.publish(window)
}

// local resolves references against the session before spending API quota.
func (p *sessionProvider) local(request huginn.CloudRequest, plan intent.Intent) ([]byte, bool) {
	switch plan.Action {
	case intent.Clarify:
		if plan.Object == intent.Note {
			return []byte(`{"question":"Which note? Try $h show the design note or $h show the release note."}`), true
		}
		return p.message(request, "question", "No new window opened. Which existing window or action did you mean?"), true
	case intent.Reuse:
		return p.reference(request), true
	case intent.Inspect:
		return p.describeLive(request), true
	case intent.RejectLive:
		return p.liveLimit(request), true
	case intent.Modify:
		if p.currentWindow == "" {
			return p.message(request, "question", "No current window. Which window should I create first?"), true
		}
	}
	return nil, false
}

func (p *sessionProvider) reference(request huginn.CloudRequest) []byte {
	if p.currentWindow == "" {
		return p.message(request, "question", "Which window should I make?")
	}
	if p.window != nil && p.window.Clock != nil {
		return p.describeLive(request)
	}
	return p.message(request, "preview", "Current window: "+p.currentWindow+".")
}

func (p *sessionProvider) recordReply(request huginn.CloudRequest, reply []byte) ([]byte, error) {
	return p.applyReply(request, intent.Parse(request), reply)
}

func (p *sessionProvider) applyReply(request huginn.CloudRequest, plan intent.Intent, reply []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(reply, &fields); err != nil {
		return nil, err
	}
	if fields["web_window"] != nil || fields["renamed"] != nil {
		return nil, huginn.ErrRejected
	}
	if plan.Object == intent.Clock {
		return p.liveLimit(request), nil
	}
	if response, ok := p.local(request, plan); ok {
		return response, nil
	}
	if plan.ReadOnly && (len(fields) != 1 || (fields["code"] == nil && fields["question"] == nil && fields["preview"] == nil && fields["reuse_window"] == nil)) {
		return p.message(request, "question", "No window changed. Please clarify the requested output."), nil
	}
	if plan.Object == intent.Source {
		if fields["code"] == nil && fields["question"] == nil {
			return p.message(request, "question", "No source was returned. Which language should I use?"), nil
		}
		return p.summarize(request, reply)
	}
	if plan.Object == intent.Vector {
		w, err := generated.Decode(reply)
		if err != nil || w == nil || w.Vector == nil || !w.Vector.Covers(request.Prompt) {
			p.draftError = true
			return p.message(request, "question", "No matching vector scene. Try simple shapes, draggable objects or bouncing circles. No window changed."), nil
		}
		return p.deliver(request, *w)
	}
	for _, key := range []string{"preview", "question"} {
		var text string
		if json.Unmarshal(fields[key], &text) == nil && generated.ClaimsLive(text) {
			if plan.Current && plan.ReadOnly {
				return p.describeLive(request), nil
			}
			return p.liveLimit(request), nil
		}
	}
	if raw, ok := fields["reuse_window"]; ok {
		var reuse bool
		if len(fields) != 1 || json.Unmarshal(raw, &reuse) != nil || !reuse {
			return nil, huginn.ErrRejected
		}
		if plan.Action == intent.Create || plan.Action == intent.Modify {
			return p.message(request, "question", "No new draft was provided. What should the window contain?"), nil
		}
		return p.reference(request), nil
	}
	window, err := generated.Decode(reply)
	if err != nil {
		p.draftError = true
		reply = []byte(`{"question":"The graphical draft did not meet the renderer's format. Try specifying the inputs and button actions."}`)
	}
	if window != nil {
		if window.Vector != nil {
			return nil, huginn.ErrRejected
		}
		if window.PromisesLive() {
			return p.liveLimit(request), nil
		}
		return p.deliver(request, *window)
	}
	return p.summarize(request, reply)
}

func (p *sessionProvider) summarize(request huginn.CloudRequest, reply []byte) ([]byte, error) {
	reply = huginn.CheckWindowPresetReply(request, reply)
	var result struct {
		Preview  string                     `json:"preview"`
		Question string                     `json:"question"`
		Code     *struct{ Language string } `json:"code"`
		Window   *struct{ Kind string }     `json:"window"`
	}
	if json.Unmarshal(reply, &result) != nil {
		return reply, nil
	}
	var summary string
	switch {
	case result.Window != nil:
		if p.window != nil {
			if err := os.Remove(p.draftPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			p.window = nil
		}
		p.currentWindow = "Calculator (built-in; open it with $s open it)"
		summary = p.currentWindow
	case result.Code != nil:
		summary = "Source draft shown in terminal (" + result.Code.Language + ")"
	case result.Question != "":
		summary = result.Question
	default:
		summary = result.Preview
	}
	p.remember(request, summary)
	return reply, nil
}

func (p *sessionProvider) remember(request huginn.CloudRequest, summary string) {
	if len(summary) > 360 {
		summary = summary[:360]
	}
	if summary != "" {
		const recentLimit = 4
		if len(p.recent) == recentLimit {
			p.recent = p.recent[1:]
		}
		p.recent = append(p.recent, deepseek.Turn{Prompt: request.Prompt, Result: summary})
	}
}

func draftTheme(request huginn.CloudRequest) string {
	theme := request.WindowPreferences[memory.Theme]
	if strings.HasPrefix(request.Prompt, "Explicit window style: ") {
		style, _, _ := strings.Cut(strings.TrimPrefix(request.Prompt, "Explicit window style: "), ";")
		for _, field := range strings.Fields(style) {
			if value, ok := strings.CutPrefix(field, "theme="); ok {
				theme = strings.TrimSuffix(value, ",")
			}
		}
	}
	if theme == "light" {
		return "light"
	}
	return "dark"
}

func run(ctx context.Context, path, ipv4, key string, offline bool) error {
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !dir.IsDir() || dir.Mode().Perm()&0o077 != 0 {
		return errors.New("online relay requires a private directory")
	}
	var client *deepseek.Client
	if !offline {
		client, err = deepseek.NewInteractive(key, ipv4)
		if err != nil {
			return err
		}
	}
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
	session, cancel := context.WithCancel(ctx)
	provider := &sessionProvider{session: session, busy: make(chan struct{}, 1), client: client, offline: offline, log: json.NewEncoder(os.Stdout),
		draftPath: filepath.Join(filepath.Dir(path), "window.json")}
	defer provider.jobs.Wait()
	defer cancel()
	server := relay.Server{Provider: provider, RenameWindow: provider.renameWindow}
	return server.Serve(ctx, conn)
}

func main() {
	path := flag.String("socket", "", "private Unix socket")
	offline := flag.Bool("offline", false, "use local windows and fixed offline examples only")
	ipv4 := flag.String("resolved-ipv4", "", "optional IPv4 resolved by the Windows host")
	flag.Parse()
	if *path == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	key := os.Getenv("DEEPSEEK_API_KEY")
	os.Unsetenv("DEEPSEEK_API_KEY")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *ipv4, key, *offline); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "huginn-online:", err)
		os.Exit(1)
	}
}
