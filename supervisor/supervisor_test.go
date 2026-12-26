package supervisor

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/testkit"
)

func TestBudgetAndSiblingCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		failure := errors.New("offline")
		var siblingCause error
		s, err := New(Worker{
			Name: "consumer", Policy: OnFailure, MaxRestarts: 2, Window: time.Minute,
			Run: func(context.Context) error { calls++; return failure },
		},
			Worker{Name: "sibling", Run: func(ctx context.Context) error { <-ctx.Done(); siblingCause = context.Cause(ctx); return ctx.Err() }})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = s.Run(t.Context())
		if !errors.Is(err, ErrExhausted) || !errors.Is(err, failure) || !errors.Is(siblingCause, failure) || calls != 3 || time.Since(start) != 300*time.Millisecond {
			t.Fatal(err, calls, siblingCause, time.Since(start))
		}
	})
}

func TestBudgetExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s, err := New(Worker{Name: "poll", Policy: OnFailure, Window: time.Second, MaxRestarts: 1, Run: func(context.Context) error {
			calls++
			if calls == 3 {
				return nil
			}
			time.Sleep(2 * time.Second)
			return errors.New("transient")
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Run(t.Context()); err != nil || calls != 3 {
			t.Fatal(err, calls)
		}
	})
}

func TestShutdownDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s, err := New(Worker{Name: "poll", Policy: Always, Window: time.Minute, MaxRestarts: 2, Run: func(context.Context) error { calls++; return nil }})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if err := s.Run(ctx); err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
	})
}

func TestApplicationEscalation(t *testing.T) {
	release := make(chan struct{})
	failure := errors.New("fatal")
	s, err := New(Worker{Name: "fatal", Run: func(context.Context) error { <-release; return failure }})
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(t.Context(), app.WithComponent(s))
	if err := a.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-a.Done():
	case <-time.After(time.Second):
		t.Fatal("no shutdown")
	}
	if err := a.Close(t.Context()); !errors.Is(err, failure) || !errors.Is(context.Cause(a.Context()), failure) {
		t.Fatal(err, context.Cause(a.Context()))
	}
}

func TestComponent(t *testing.T) {
	testkit.TestComponent(t, func() app.Provider {
		s, err := New(Worker{Name: "worker", Run: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}, testkit.WithLeakCheck())
}

func TestRejectUnboundedRestart(t *testing.T) {
	if _, err := New(Worker{Name: "loop", Policy: Always, Run: func(context.Context) error { return nil }}); err == nil {
		t.Fatal("accepted missing budget")
	}
}
