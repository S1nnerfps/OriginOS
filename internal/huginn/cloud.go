package huginn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

type cloudReply struct {
	Plan        *Plan        `json:"plan"`
	Preview     *string      `json:"preview"`
	Question    *string      `json:"question"`
	Unsupported *bool        `json:"unsupported"`
	Window      *WindowDraft `json:"window"`
}

func (e Engine) runCloud(ctx context.Context, request CloudRequest, allowCloud bool) (Result, error) {
	result := Result{Mode: request.Mode}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if e.Cloud == nil {
		result.Status, result.Message = ERGI, "Cloud proxy is unavailable."
		return result, nil
	}
	if !allowCloud {
		result.Status, result.Message = ERGI, "This request needs authorization to use the cloud proxy."
		return result, nil
	}
	timeout := e.CloudTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	cloudCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	data, err := e.Cloud.Reply(cloudCtx, request)
	if errors.Is(ctx.Err(), context.Canceled) {
		return result, ctx.Err()
	}
	switch {
	case errors.Is(cloudCtx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		result.Status, result.Message = BLINDR, "Cloud request timed out."
	case errors.Is(err, ErrUnavailable):
		result.Status, result.Message = BLINDR, "Cloud service is unreachable."
	case errors.Is(err, ErrQuota):
		result.Status, result.Message = BLINDR, "Cloud quota exhausted."
	case errors.Is(err, ErrRejected):
		result.Status, result.Message = DUMBR, "Cloud service rejected the request."
	case err != nil:
		result.Status, result.Message = DUMBR, "Cloud service did not return a usable reply."
	default:
		return e.handleReply(ctx, result, CheckWindowPresetReply(request, data))
	}
	return result, nil
}

func (e Engine) handleReply(ctx context.Context, result Result, data []byte) (Result, error) {
	reply, ok := decodeReply(data)
	if ok {
		switch {
		case reply.Unsupported != nil && *reply.Unsupported:
			result.Status, result.Message = ERGI, "No supported operation for this command type."
			return result, nil
		case reply.Question != nil && strings.TrimSpace(*reply.Question) != "":
			result.Status, result.Message = DEYFTH, *reply.Question
			return result, nil
		case result.Mode == Othr && reply.Preview != nil && strings.TrimSpace(*reply.Preview) != "":
			result.Preview = *reply.Preview
			return result, nil
		case result.Mode == Othr && reply.Window != nil && knownWindowPreset(reply.Window.Kind):
			result.Window = reply.Window
			return result, nil
		case reply.Plan != nil:
			return e.execute(ctx, result, *reply.Plan, true)
		}
	}
	result.Status, result.Message = DUMBR, "Cloud reply does not match the requested command type or a supported operation."
	return result, nil
}

func decodeReply(data []byte) (cloudReply, bool) {
	var reply cloudReply
	if len(data) > MaxReplyBytes {
		return reply, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reply) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return reply, false
	}
	if reply.Window != nil {
		return reply, reply.Plan == nil && reply.Preview == nil && reply.Question == nil && reply.Unsupported == nil
	}
	switch {
	case reply.Plan != nil:
		return reply, reply.Preview == nil && reply.Question == nil && reply.Unsupported == nil
	case reply.Preview != nil:
		return reply, reply.Question == nil && reply.Unsupported == nil
	case reply.Question != nil:
		return reply, reply.Unsupported == nil
	default:
		return reply, reply.Unsupported != nil
	}
}
