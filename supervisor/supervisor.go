// Package supervisor runs named worker functions with independent restart
// budgets. Workers must release resources before returning and honor context
// cancellation. Panics retain normal Go behavior.
package supervisor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/retry"
)

// Policy determines which exits count against a worker's restart budget.
type Policy uint8

const (
	Never Policy = iota
	OnFailure
	Always
)

// Worker specifies one serial worker loop. Restarting policies require a
// positive MaxRestarts and Window. The initial call is free.
type Worker struct {
	Name        string
	Run         func(context.Context) error
	Policy      Policy
	MaxRestarts int
	Window      time.Duration
	Backoff     retry.Backoff
}

// ErrExhausted identifies a restart budget failure. The last worker error,
// when present, is also available through errors.Is.
var ErrExhausted = errors.New("supervisor: restart budget exhausted")

// Supervisor is a single-use group. One terminal failure cancels siblings.
type Supervisor struct {
	workers []Worker
	mu      sync.Mutex
	cancel  context.CancelCauseFunc
	done    chan struct{}
	failure error
	closed  bool
}

// New validates and copies the worker definitions.
func New(workers ...Worker) (*Supervisor, error) {
	if len(workers) == 0 {
		return nil, errors.New("supervisor: at least one worker required")
	}
	names := make(map[string]bool)
	for _, w := range workers {
		if w.Name == "" || names[w.Name] || w.Run == nil || w.Policy > Always {
			return nil, fmt.Errorf("supervisor: invalid or duplicate worker %q", w.Name)
		}
		names[w.Name] = true
		if w.Policy != Never {
			if w.MaxRestarts < 1 || w.Window <= 0 {
				return nil, fmt.Errorf("supervisor: %s requires a restart budget", w.Name)
			}
			if err := w.Backoff.Validate(); err != nil {
				return nil, fmt.Errorf("supervisor: %s: %w", w.Name, err)
			}
		}
	}
	return &Supervisor{workers: append([]Worker(nil), workers...), done: make(chan struct{})}, nil
}

func (w Worker) loop(ctx context.Context) error {
	var restarts []time.Time
	for ctx.Err() == nil {
		err := w.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if w.Policy == Never || w.Policy == OnFailure && err == nil {
			return err
		}
		cutoff := time.Now().Add(-w.Window)
		for len(restarts) > 0 && !restarts[0].After(cutoff) {
			restarts = restarts[1:]
		}
		if len(restarts) >= w.MaxRestarts {
			return errors.Join(ErrExhausted, err)
		}
		if err := w.Backoff.Wait(ctx, len(restarts)+1); err != nil {
			return nil
		}
		restarts = append(restarts, time.Now())
	}
	return nil
}

// Run starts a standalone group and joins all workers. Parent cancellation
// is a normal shutdown; a terminal worker failure is returned.
func (s *Supervisor) Run(ctx context.Context) error {
	if err := s.launch(ctx, nil); err != nil {
		return err
	}
	<-s.done
	return s.failure
}

// Component starts workers with the application runtime. A terminal failure
// requests shutdown with its cause and is also reported by Stop.
func (s *Supervisor) Component() *app.Component {
	return app.NewComponent(app.WithName("supervisor"), app.WithOnStart(func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		runtime := app.MustGet[app.RuntimeContext](ctx)
		return s.launch(runtime.Context, app.MustGet[app.RequestShutdownCauseFunc](ctx))
	}), app.WithOnStop(s.Stop))
}

func (s *Supervisor) launch(parent context.Context, shutdown app.RequestShutdownCauseFunc) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil || s.closed {
		return errors.New("supervisor: already started or stopped")
	}
	ctx, cancel := context.WithCancelCause(parent)
	s.cancel = cancel
	var wg sync.WaitGroup
	var once sync.Once
	for _, w := range s.workers {
		wg.Go(func() {
			if err := w.loop(ctx); err != nil {
				once.Do(func() {
					s.failure = fmt.Errorf("worker %s: %w", w.Name, err)
					cancel(s.failure)
					if shutdown != nil {
						shutdown(s.failure)
					}
				})
			}
		})
	}
	go func() { wg.Wait(); cancel(nil); close(s.done) }()
	return nil
}

// Stop cancels all workers and waits within ctx. Retry after a deadline to
// wait for outstanding callbacks. A recorded terminal error is preserved.
func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel(nil)
	select {
	case <-s.done:
		return s.failure
	case <-ctx.Done():
		return ctx.Err()
	}
}
