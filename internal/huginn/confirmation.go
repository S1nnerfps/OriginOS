package huginn

import (
	"context"
	"sync/atomic"
)

// Confirmation binds one decision to the operation and executor from Run.
// Copies of the handle share the same decision, and cannot replay an operation.
type Confirmation struct {
	resolve func(context.Context, bool) (Result, error)
}

func newConfirmation(original context.Context, executor Executor, plan Plan, mode Mode) *Confirmation {
	var decided atomic.Bool
	return &Confirmation{resolve: func(ctx context.Context, approved bool) (Result, error) {
		result := Result{Mode: mode}
		if !decided.CompareAndSwap(false, true) {
			result.Status, result.Message = DEYFTH, "This confirmation has ended. Submit a new command."
			return result, nil
		}
		if !approved {
			result.Message = "Operation cancelled."
			return result, nil
		}
		if err := original.Err(); err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		return executePlan(ctx, executor, plan, result)
	}}
}

func (c *Confirmation) Decide(ctx context.Context, approved bool) (Result, error) {
	if c == nil || c.resolve == nil {
		return Result{Status: DEYFTH, Message: "Submit an operation before confirming it."}, nil
	}
	return c.resolve(ctx, approved)
}
