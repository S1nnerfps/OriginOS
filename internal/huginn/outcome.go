package huginn

import (
	"context"
	"fmt"
)

// ExecutionError marks a failure from the local executor. OutputBytes counts
// data already returned to the caller. The original cause remains available
// through errors.Is and errors.As.
type ExecutionError struct {
	Action      string
	OutputBytes int
	Err         error
}

func (e *ExecutionError) Error() string {
	return fmt.Sprintf("%s failed after %d output bytes: %v", e.Action, e.OutputBytes, e.Err)
}

func (e *ExecutionError) Unwrap() error { return e.Err }

func executePlan(ctx context.Context, executor Executor, plan Plan, result Result) (Result, error) {
	output, err := executor(ctx, plan)
	result.Output = output
	if err != nil {
		return result, &ExecutionError{Action: plan.Action, OutputBytes: len(output), Err: err}
	}
	return result, nil
}
