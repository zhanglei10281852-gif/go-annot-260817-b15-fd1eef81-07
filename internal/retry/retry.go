// Package retry provides a small, context-aware retry helper used by the
// reconciliation engine to make every I/O step resilient to transient failures.
package retry

import (
	"context"
	"errors"
	"time"
)

// ErrCannotRetry is returned when an operation never succeeds within the
// configured attempt budget.
var ErrCannotRetry = errors.New("retry: operation failed after max attempts")

// Do invokes fn up to maxAttempts times, sleeping backoff between attempts.
// It stops early when ctx is cancelled. The last error is returned joined
// with ErrCannotRetry when attempts are exhausted.
func Do(ctx context.Context, maxAttempts int, backoff time.Duration, fn func(context.Context) error) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn(ctx)
		if err == nil {
			return nil
		}
		lastErr = err
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
	}
	return errors.Join(ErrCannotRetry, lastErr)
}
