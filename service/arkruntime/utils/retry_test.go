package utils

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryPreservesSubSecondBackoff(t *testing.T) {
	retryErr := errors.New("rate limited")
	retryLimitErr := errors.New("retry limit reached")
	attempts := 0

	start := time.Now()
	err := Retry(
		context.Background(),
		RetryPolicy{
			MaxAttempts:    1,
			InitialBackoff: 500 * time.Millisecond,
			MaxBackoff:     8 * time.Second,
		},
		func() bool { return true },
		func() error {
			attempts++
			return retryErr
		},
		retryLimitErr,
		func(error) bool { return true },
	)
	elapsed := time.Since(start)

	if !errors.Is(err, retryLimitErr) {
		t.Fatalf("Retry() error = %v, want %v", err, retryLimitErr)
	}
	if attempts != 2 {
		t.Fatalf("Retry() made %d attempts, want 2", attempts)
	}
	// The first retry uses a 1s backoff multiplied by a 0.75-1.0 jitter,
	// so it should wait 750ms-1s. Truncating the duration to whole seconds
	// drops the wait to 0s and makes the retry immediate.
	if elapsed < 500*time.Millisecond {
		t.Fatalf("first retry waited only %v; want at least 500ms", elapsed)
	}
}
