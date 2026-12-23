// Package deepseek adapts DeepSeek Chat Completions to the Huginn wire contract.
package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"originos/internal/huginn"
	"originos/internal/huginn/intent"
)

const (
	DefaultModel     = "deepseek-flash"
	chatEndpoint     = "https://api.deepseek.com/chat/completions"
	maxResponseBytes = 1 << 20
	MaxOutputTokens  = 768
)

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	CacheHitTokens   int `json:"prompt_cache_hit_tokens"`
	CacheMissTokens  int `json:"prompt_cache_miss_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type Client struct {
	model        string
	key          string
	endpoint     string
	http         *http.Client
	instructions string
	interactive  bool
}

func New(apiKey, model string) (*Client, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" || strings.ContainsAny(apiKey, " \r\n\t") {
		return nil, errors.New("set DEEPSEEK_API_KEY to a valid credential")
	}
	if model == "" {
		model = DefaultModel
	}
	return &Client{
		model: model, key: apiKey, endpoint: chatEndpoint, instructions: plannerInstructions,
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type typedOption struct {
	Type string `json:"type"`
}

type chatRequest struct {
	Model          string      `json:"model"`
	Messages       []message   `json:"messages"`
	ResponseFormat typedOption `json:"response_format"`
	Thinking       typedOption `json:"thinking"`
	MaxTokens      int         `json:"max_tokens"`
}

type chatResponse struct {
	Usage   *Usage `json:"usage"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

const plannerInstructions = `Return exactly one JSON object for OriginOS Huginn.
The user message is a JSON object with a mode, prompt and optional window_preferences.
Use only these response forms:
{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}
{"plan":{"action":"demo.list","args":{}}}
{"preview":"A brief draft"}
{"question":"Which note should I read?"}
{"unsupported":true}
For mode hugr propose one read or list operation. The demo notes are /demo/release-note (latest release) and /demo/design-note. Use a question for ambiguous targets and unsupported for requests outside these capabilities. Never claim to have read a file.
For mode othr return a preview or a question, never a plan. Apply window_preferences only as defaults for omitted style. When used, name the style values in the preview. Follow explicit style from the prompt. Keep previews short.
The host independently validates plans and executes supported operations.`

func (c *Client) Reply(ctx context.Context, request huginn.CloudRequest) ([]byte, error) {
	body, _, err := c.Complete(ctx, request)
	return body, err
}

// Complete also returns usage when reported by DeepSeek, even for an incomplete
// completion. The caller can track usage without sharing mutable per-call state.
func (c *Client) Complete(ctx context.Context, request huginn.CloudRequest) ([]byte, *Usage, error) {
	return c.complete(ctx, request, Conversation{}, false)
}

func (c *Client) complete(ctx context.Context, request huginn.CloudRequest, conversation Conversation, program bool) ([]byte, *Usage, error) {
	if request.Mode != huginn.Hugr && request.Mode != huginn.Othr {
		return nil, nil, huginn.ErrRejected
	}
	var payload any = request
	if c.interactive && request.Mode == huginn.Othr {
		payload = struct {
			huginn.CloudRequest
			Conversation `json:"session"`
		}{request, conversation}
	}
	userMessage, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	instructions := c.instructions
	budget := MaxOutputTokens
	if program {
		instructions = programInstructions
		budget = ProgramTokens
	} else if c.interactive && request.Mode == huginn.Othr {
		if intent.Parse(request).Object == intent.Vector {
			instructions = vectorInstructions
			budget = 3072
		} else {
			instructions += windowPresetInstructions(request)
		}
	}
	body, err := json.Marshal(chatRequest{
		Model: c.model,
		Messages: []message{
			{Role: "system", Content: instructions},
			{Role: "user", Content: string(userMessage)},
		},
		ResponseFormat: typedOption{Type: "json_object"},
		Thinking:       typedOption{Type: "disabled"},
		MaxTokens:      budget,
	})
	if err != nil {
		return nil, nil, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	httpRequest.Header.Set("Authorization", "Bearer "+c.key)
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return nil, nil, transportError(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, nil, statusError(response.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, nil, transportError(ctx, err)
	}
	if len(raw) > maxResponseBytes {
		return nil, nil, errors.New("DeepSeek response exceeds the size limit")
	}
	var completion chatResponse
	if !validUnicode(raw) || json.Unmarshal(raw, &completion) != nil {
		return nil, nil, errors.New("invalid DeepSeek response envelope")
	}
	if len(completion.Choices) != 1 {
		return nil, completion.Usage, errors.New("DeepSeek returned an unexpected number of choices")
	}
	choice := completion.Choices[0]
	switch choice.FinishReason {
	case "content_filter":
		return nil, completion.Usage, huginn.ErrRejected
	case "insufficient_system_resource":
		return nil, completion.Usage, huginn.ErrUnavailable
	case "length":
		if program {
			return nil, completion.Usage, ErrTruncated
		}
		if c.interactive && request.Mode == huginn.Othr {
			return []byte(`{"question":"The generated draft reached the response limit before it was complete. Which part should I draft first?"}`), completion.Usage, nil
		}
		return nil, completion.Usage, errors.New("DeepSeek completion ended before a usable result")
	case "stop":
	default:
		return nil, completion.Usage, errors.New("DeepSeek completion ended before a usable result")
	}
	content := bytes.TrimSpace([]byte(choice.Message.Content))
	if len(content) == 0 || len(content) > huginn.MaxReplyBytes || content[0] != '{' || !json.Valid(content) || !validUnicode(content) {
		return nil, completion.Usage, errors.New("DeepSeek did not return a bounded JSON object")
	}
	return content, completion.Usage, nil
}

func statusError(status int) error {
	var reason error
	switch {
	case status == http.StatusPaymentRequired || status == http.StatusTooManyRequests:
		reason = huginn.ErrQuota
	case status == http.StatusRequestTimeout || status >= 500:
		reason = huginn.ErrUnavailable
	default:
		reason = huginn.ErrRejected
	}
	return fmt.Errorf("DeepSeek HTTP %d: %w", status, reason)
}

func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	// Avoid including URLs, response bodies, or credentials in diagnostic output.
	return huginn.ErrUnavailable
}

// encoding/json silently substitutes U+FFFD for invalid UTF-8 or a lone
// surrogate. Check both JSON layers before decoding a source attachment.
// Skip escaped backslashes so a literal "\uD800" in source survives.
func validUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) || data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		n, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n >= 0xdc00 || i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
			return false
		}
		low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
