package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"originos/internal/huginn"
	"originos/internal/huginn/deepseek"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type artifact struct {
	Status   string `json:"status"`
	Language string `json:"language,omitempty"`
	Source   string `json:"source,omitempty"`
}

func (a artifact) save(path string) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	temp := strings.TrimSuffix(path, ".json") + ".tmp"
	if err = os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func checkProgram(data []byte, err error) artifact {
	if errors.Is(err, deepseek.ErrTruncated) {
		return artifact{Status: "truncated"}
	}
	if err != nil {
		return artifact{Status: "failed"}
	}
	var result struct {
		Language, Source string
		Complete         bool
	}
	bad := artifact{Status: "incomplete"}
	if !utf8.Valid(data) || json.Unmarshal(data, &result) != nil || !result.Complete {
		return bad
	}
	s := strings.TrimSpace(result.Source)
	if s == "" || strings.ContainsRune(s, 0) || strings.HasPrefix(s, "\x60\x60\x60") {
		return bad
	}
	lang := strings.ToLower(result.Language)
	switch lang {
	case "html":
		lower := strings.ToLower(s)
		if !strings.HasPrefix(lower, "<!doctype html>") || !strings.HasSuffix(lower, "</html>") || !strings.Contains(lower, "<body") || !strings.Contains(lower, "</body>") {
			return bad
		}
	case "python", "javascript", "go", "c", "rust", "svg", "java", "cpp", "css", "text":
	default:
		return bad
	}
	return artifact{Status: "ready", Language: lang, Source: result.Source}
}

func (p *sessionProvider) writeEvent(event any) error {
	p.audit.Lock()
	defer p.audit.Unlock()
	return p.log.Encode(event)
}

// Only the relay goroutine touches count, recent turns and the active window.
// The worker receives a snapshot and publishes no executable window data.
func (p *sessionProvider) startProgram(r huginn.CloudRequest) ([]byte, error) {
	select {
	case p.busy <- struct{}{}:
	default:
		return []byte(`{"question":"A program is still generating. Check Programs on the display before retrying."}`), nil
	}
	id := p.count + 1
	path := filepath.Join(filepath.Dir(p.draftPath), fmt.Sprintf("program-%d.json", id))
	if err := (artifact{Status: "pending"}).save(path); err != nil {
		<-p.busy
		return nil, err
	}
	p.count = id
	snapshot := deepseek.Conversation{Window: p.currentWindow, Recent: append([]deepseek.Turn(nil), p.recent...)}
	p.jobs.Add(1)
	go func() {
		defer p.jobs.Done()
		defer func() { <-p.busy }()
		started := time.Now()
		ctx, cancel := context.WithTimeout(p.session, 180*time.Second)
		defer cancel()
		data, usage, err := p.client.CompleteProgram(ctx, r, snapshot)
		result := checkProgram(data, err)
		if err := p.writeEvent(map[string]any{"request": id, "mode": r.Mode, "elapsed_ms": time.Since(started).Milliseconds(), "usage": usage, "program": result.Status}); err != nil {
			result = artifact{Status: "failed"}
		}
		if result.save(path) != nil {
			os.Remove(path)
		}
	}()
	return p.message(r, "preview", fmt.Sprintf("Program #%d started. Open Programs on the OriginOS display to check status and save or download before shutdown. Review before running.", id)), nil
}

var snippetLanguage = regexp.MustCompile(`^[a-z0-9+#-]{1,16}$`)

// A terminal preview can escape controls and adds a final line break. Save
// the decoded JSON string separately, without interpreting its contents.
// Snippets remain text attachments, never launchable program artifacts.
func (p *sessionProvider) attachSnippet(reply []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(reply, &fields) != nil || fields["code"] == nil {
		return reply, nil
	}
	var code struct{ Language, Source string }
	d := json.NewDecoder(bytes.NewReader(fields["code"]))
	d.DisallowUnknownFields()
	if len(fields) != 1 || !utf8.Valid(reply) || d.Decode(&code) != nil || !snippetLanguage.MatchString(code.Language) || strings.TrimSpace(code.Source) == "" || strings.ContainsRune(code.Source, 0) {
		return nil, huginn.ErrRejected
	}
	name := fmt.Sprintf("program-%d.json", p.count)
	item := artifact{Status: "ready", Language: "text", Source: code.Source}
	if err := item.save(filepath.Join(filepath.Dir(p.draftPath), name)); err != nil {
		return nil, err
	}
	// programs/huginn_relay.h has a 4096-byte inline result limit.
	if len(reply) > 4096 {
		return json.Marshal(map[string]string{"preview": fmt.Sprintf("Source #%d exceeds the terminal limit. Download the original UTF-8 text from Programs.", p.count)})
	}
	return reply, nil
}
