package workerpool

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/testkit"
)

func TestContract(t *testing.T) {
	testkit.TestComponent(t, func() app.Provider {
		p, err := New(Config{Workers: 2, QueueSize: 1}, func(context.Context, int) {})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}, testkit.WithLeakCheck())
}

func TestAdmissionAndDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var seen []int
		p, err := New(Config{Workers: 1, QueueSize: 1}, func(_ context.Context, i int) { <-release; seen = append(seen, i) })
		if err != nil {
			t.Fatal(err)
		}
		if p.TrySubmit(0) != ErrNotStarted {
			t.Fatal("admission before start")
		}
		if err := p.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{1, 2} {
			if err := p.Submit(t.Context(), i); err != nil {
				t.Fatal(err)
			}
		}
		if p.TrySubmit(3) != ErrFull {
			t.Fatal("queue not bounded")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if !errors.Is(p.Submit(ctx, 3), context.DeadlineExceeded) {
			t.Fatal("submit missed deadline")
		}
		submitted := make(chan error, 1)
		go func() { submitted <- p.Submit(t.Context(), 4) }()
		synctest.Wait()
		stopped := make(chan error, 1)
		go func() { stopped <- p.Stop(t.Context()) }()
		if <-submitted != ErrClosed {
			t.Fatal("blocked submission accepted")
		}
		close(release)
		if err := <-stopped; err != nil || len(seen) != 2 || seen[0] != 1 || seen[1] != 2 {
			t.Fatal(seen, err)
		}
	})
}

func TestCancelAndTimeout(t *testing.T) {
	for _, immediate := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var calls int
			p, err := New(Config{Workers: 1, QueueSize: 1, CancelOnStop: immediate}, func(ctx context.Context, i int) { calls++; <-ctx.Done() })
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := p.Submit(t.Context(), 1); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Wait()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err = p.Stop(ctx)
			if immediate && err != nil || !immediate && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if err := p.Stop(t.Context()); err != nil || calls != 1 {
				t.Fatal(err, calls)
			}
		})
	}
}

func TestConcurrentShutdown(t *testing.T) {
	p, err := New(Config{Workers: 4, QueueSize: 2}, func(context.Context, int) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if err := p.Submit(t.Context(), 1); err != nil && err != ErrClosed {
				t.Error(err)
			}
		})
	}
	if err := p.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}
