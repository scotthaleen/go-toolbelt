package retry

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		p := Policy{Attempts: 5, Backoff: Backoff{Initial: time.Second, Max: 3 * time.Second}}
		failure := errors.New("transient")
		calls := 0
		err := Do(t.Context(), p, func(context.Context) error { calls++; return failure })
		if err != failure || calls != 5 || time.Since(start) != 9*time.Second {
			t.Fatal(err, calls, time.Since(start))
		}
		p.RetryIf = func(error) bool { return false }
		if Do(t.Context(), p, func(context.Context) error { calls++; return failure }) != failure || calls != 6 {
			t.Fatal(calls)
		}
	})
}

func TestCancelBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		calls := 0
		err := Do(ctx, Policy{Attempts: 3}, func(context.Context) error { calls++; return errors.New("again") })
		if err != context.DeadlineExceeded || calls != 1 {
			t.Fatal(err, calls)
		}
	})
}

func TestJitterAndSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		err := Do(t.Context(), Policy{Attempts: 4, Backoff: Backoff{Jitter: true}}, func(context.Context) error {
			calls++
			if calls == 1 {
				return errors.New("again")
			}
			return nil
		})
		if err != nil || calls != 2 || time.Since(start) > 100*time.Millisecond {
			t.Fatal(err, calls)
		}
	})
}
