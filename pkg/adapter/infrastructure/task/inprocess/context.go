package inprocess

import "context"

// mergeContexts preserves the dispatched caller's values and deadline while
// tying the execution to the process lifetime. Canceling either parent stops
// the job; an earlier runtime deadline bounds execution as well.
func mergeContexts(runtimeCtx, callerCtx context.Context) (context.Context, context.CancelFunc) {
	deadline, hasDeadline := runtimeCtx.Deadline()
	var merged context.Context
	var cancel context.CancelFunc
	if hasDeadline {
		merged, cancel = context.WithDeadline(callerCtx, deadline)
	} else {
		merged, cancel = context.WithCancel(callerCtx)
	}

	stop := context.AfterFunc(runtimeCtx, cancel)
	if runtimeCtx.Err() != nil {
		cancel()
	}

	return merged, func() {
		stop()
		cancel()
	}
}
