package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"originos/internal/huginn"
	"originos/internal/huginn/memory"
)

// Client implements huginn.Provider on a connection owned by the caller.
// Requests serialize on the stream. Cancellation during an exchange closes
// the stream so a late response cannot be returned for a different request.
type Client struct {
	conn net.Conn
	gate chan struct{}
}

func NewClient(conn net.Conn) *Client {
	return &Client{conn: conn, gate: make(chan struct{}, 1)}
}

func (c *Client) Close() error {
	return c.conn.Close()
}

func (c *Client) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	if !validRequest(request) {
		return nil, ErrProtocol
	}
	data, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.conn.Close() })
	defer stop()
	if err := writeFrame(c.conn, requestFrame, data); err != nil {
		return nil, c.streamError(ctx, err)
	}
	kind, payload, err := readFrame(c.conn)
	if err != nil {
		return nil, c.streamError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, c.streamError(ctx, err)
	}
	switch kind {
	case resultFrame:
		return payload, nil
	case quotaFrame:
		return nil, huginn.ErrQuota
	case unavailableFrame:
		return nil, huginn.ErrUnavailable
	case rejectedFrame:
		return nil, huginn.ErrRejected
	case timeoutFrame:
		return nil, context.DeadlineExceeded
	case invalidFrame:
		return nil, ErrProtocol
	default:
		return nil, c.streamError(ctx, ErrProtocol)
	}
}

func (c *Client) streamError(ctx context.Context, err error) error {
	c.conn.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrProtocol) {
		return ErrProtocol
	}
	return huginn.ErrUnavailable
}

type Server struct {
	Provider       huginn.Provider
	RequestTimeout time.Duration      // Defaults to 25 seconds.
	RenameWindow   func(string) error // Local generated window, when available.
}

// Serve owns conn through the end of the session. The provider is selected by
// the host. Relay requests can return plans and drafts only.
func (s Server) Serve(ctx context.Context, conn net.Conn) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	for {
		kind, payload, err := readFrame(conn)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if kind != requestFrame {
			return ErrProtocol
		}
		responseKind, response := s.handle(ctx, payload)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := writeFrame(conn, responseKind, response); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
}

func (s Server) handle(ctx context.Context, payload []byte) (frameKind, []byte) {
	var envelope struct {
		huginn.CloudRequest
		RenameWindow *string `json:"rename_window"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(payload) || decoder.Decode(&envelope) != nil ||
		decoder.Decode(new(json.RawMessage)) != io.EOF {
		return invalidFrame, nil
	}
	request := envelope.CloudRequest
	// Renaming a browser window uses the same channel but no inference.
	// Reject mixed envelopes before invoking the host callback or provider.
	if envelope.RenameWindow != nil {
		if s.RenameWindow == nil || request.Mode != "" || request.Prompt != "" || request.WindowPreferences != nil ||
			s.RenameWindow(*envelope.RenameWindow) != nil {
			return rejectedFrame, nil
		}
		return resultFrame, []byte(`{"renamed":true}`)
	}
	if !validRequest(request) {
		return invalidFrame, nil
	}
	if s.Provider == nil {
		return unavailableFrame, nil
	}
	timeout := s.RequestTimeout
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply, err := s.Provider.Reply(requestCtx, request)
	switch {
	case errors.Is(requestCtx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return timeoutFrame, nil
	case errors.Is(err, huginn.ErrUnavailable):
		return unavailableFrame, nil
	case errors.Is(err, huginn.ErrQuota):
		return quotaFrame, nil
	case errors.Is(err, huginn.ErrRejected):
		return rejectedFrame, nil
	case err != nil:
		return invalidFrame, nil
	}
	reply = huginn.CheckWindowPresetReply(request, reply)
	if len(reply) > huginn.MaxReplyBytes || !json.Valid(reply) {
		return invalidFrame, nil
	}
	return resultFrame, reply
}

func validRequest(request huginn.CloudRequest) bool {
	if request.Mode != huginn.Hugr && request.Mode != huginn.Othr {
		return false
	}
	if len(request.Prompt) > huginn.MaxRequestBytes || !utf8.ValidString(request.Prompt) ||
		strings.TrimSpace(request.Prompt) == "" {
		return false
	}
	if request.Mode == huginn.Hugr && len(request.WindowPreferences) > 0 {
		return false
	}
	for field, value := range request.WindowPreferences {
		switch field {
		case memory.Theme, memory.Palette, memory.Font, memory.Density, memory.Border:
		default:
			return false
		}
		if len(value) > 256 || !utf8.ValidString(value) || value == "" || strings.TrimSpace(value) != value ||
			strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}
