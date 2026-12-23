package main

import (
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"originos/internal/huginn"
	"originos/internal/huginn/generated"
)

// Revisions belong to the display, independently of model calls and renames.
func (p *sessionProvider) deliver(request huginn.CloudRequest, window generated.Window) ([]byte, error) {
	window.Revision = p.revision + 1
	window.Theme = draftTheme(request)
	if err := p.publish(window); err != nil {
		return nil, err
	}
	p.revision = window.Revision
	p.remember(request, p.currentWindow)
	return json.Marshal(map[string]string{"web_window": window.Title})
}

func (p *sessionProvider) message(request huginn.CloudRequest, kind, text string) []byte {
	p.remember(request, text)
	out, _ := json.Marshal(map[string]string{kind: text})
	return out
}

func (p *sessionProvider) liveLimit(request huginn.CloudRequest) []byte {
	p.draftError = true
	text := generated.MissingLive(request.Prompt)
	if p.currentWindow == "" {
		text += " No window created."
	} else {
		text += " The previous window is unchanged."
	}
	return p.message(request, "question", text)
}

// Read the revision and host modification time from the same inode. Renames
// preserve a revision; replacement and a new session invalidate old evidence.
func (p *sessionProvider) recentTicks() bool {
	f, err := os.Open(p.draftPath + ".tick")
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	age := time.Since(info.ModTime())
	if age < 0 || age > 4*time.Second {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, 32))
	return err == nil && string(data) == strconv.Itoa(p.window.Revision)
}

func (p *sessionProvider) describeLive(request huginn.CloudRequest) []byte {
	text := "No window is active. There is no live display."
	if p.window != nil && p.window.Clock != nil {
		text = p.currentWindow
		if p.recentTicks() {
			text += ". The browser reported consecutive ticks within the last 4 seconds."
		} else {
			text += ". Live updates not confirmed. Open the display page and keep it visible for two seconds, then check again."
		}
	} else if p.window != nil && p.window.Vector != nil {
		text = p.currentWindow + ". No live data feed. Playback is not confirmed."
	} else if p.currentWindow != "" {
		text = p.currentWindow + ". This window has no live source or automatic refresh."
	}
	// A momentary status is not a durable fact for the model's turn history.
	reply, _ := json.Marshal(map[string]string{"preview": text})
	return reply
}

// Keep -OfflineProxy on exactly the same publication and rename paths. Only
// the two original fixture requests stand in for the remote provider.
func (p *sessionProvider) fixture(request huginn.CloudRequest) ([]byte, error) {
	prompt := strings.ToLower(request.Prompt)
	if request.Mode == huginn.Othr && (prompt == "draft a calculator window" ||
		strings.HasPrefix(prompt, "explicit window style: ") && strings.HasSuffix(prompt, "; draft a calculator window")) {
		return p.recordReply(request, []byte(`{"window":{"kind":"calculator"}}`))
	}
	if request.Mode == huginn.Hugr && prompt == "find the latest release note" {
		return []byte(`{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}`), nil
	}
	return []byte(`{"unsupported":true}`), nil
}
