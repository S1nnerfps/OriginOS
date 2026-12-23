package deepseek

import (
	"context"
	"errors"
	"net/http"
	"originos/internal/huginn"
	"time"
)

const ProgramTokens = 12288

var ErrTruncated = errors.New("program output truncated")

const programInstructions = `Return exactly one JSON object {"language":"html","source":"...","complete":true}. Generate a complete, working single file for the requested program. Use HTML with inline CSS and vanilla JS by default, unless a different language is requested. HTML must begin with <!doctype html> and end with </html>. No Markdown, placeholders, external dependencies, storage or network requests. Implement every requested interaction and all game rules. Use concise code, minimal styling and original graphics. Put complete:true last only after finishing the source. If unable return {"complete":false}.`

// CompleteProgram never uses the terminal reply path. Its caller owns a
// session-level timeout independent of the short relay exchange.
func (c *Client) CompleteProgram(ctx context.Context, r huginn.CloudRequest, session Conversation) ([]byte, *Usage, error) {
	if !c.interactive || r.Mode != huginn.Othr {
		return nil, nil, huginn.ErrRejected
	}
	long := *c
	long.http = &http.Client{Transport: c.http.Transport, CheckRedirect: c.http.CheckRedirect, Timeout: 180 * time.Second}
	return long.complete(ctx, r, session, true)
}
