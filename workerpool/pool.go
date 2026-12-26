// Package workerpool runs jobs with bounded concurrency and queue capacity.
package workerpool

import (
	"context"
	"errors"
	"sync"

	"github.com/scotthaleen/go-app"
)

var (
	ErrFull       = errors.New("workerpool: queue full")
	ErrNotStarted = errors.New("workerpool: not started")
	ErrClosed     = errors.New("workerpool: closed")
)

// Config specifies positive worker and queue limits. CancelOnStop discards
// queued jobs and cancels active handlers instead of draining accepted jobs.
type Config struct {
	Workers      int
	QueueSize    int
	CancelOnStop bool
}

// Pool is a single-use app.Provider. The handler owns error reporting and
// must respect cancellation. It must not wait for its own pool to stop.
type Pool[T any] struct {
	cfg           Config
	handle        func(context.Context, T)
	mu            sync.Mutex
	jobs          chan T
	slots         chan struct{}
	closing, done chan struct{}
	cancel        context.CancelFunc
	closed        bool
}

// New constructs an idle pool. Call Start or register it with go-app.
func New[T any](cfg Config, handle func(context.Context, T)) (*Pool[T], error) {
	if cfg.Workers <= 0 || cfg.QueueSize <= 0 || handle == nil {
		return nil, errors.New("workerpool: positive workers, queue size and a handler required")
	}
	return &Pool[T]{cfg: cfg, handle: handle, jobs: make(chan T, cfg.QueueSize), slots: make(chan struct{}, cfg.QueueSize), closing: make(chan struct{}), done: make(chan struct{})}, nil
}

// Component adapts the pool to go-app.
func (p *Pool[T]) Component() *app.Component {
	return app.NewComponent(app.WithName("workerpool"), app.WithOnStart(p.Start), app.WithOnStop(p.Stop))
}

// Start launches workers. ctx controls startup only. Stop owns cancellation
// so a canceled application can still drain work during ordered shutdown.
func (p *Pool[T]) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrClosed
	}
	if p.cancel != nil {
		return errors.New("workerpool: already started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	base := context.Background()
	if runtime, ok := app.Get[app.RuntimeContext](ctx); ok {
		base = context.WithoutCancel(runtime.Context)
	}
	run, cancel := context.WithCancel(base)
	p.cancel = cancel
	var wg sync.WaitGroup
	for range p.cfg.Workers {
		wg.Go(func() {
			for job := range p.jobs {
				<-p.slots
				if run.Err() == nil {
					p.handle(run, job)
				}
			}
		})
	}
	go func() { wg.Wait(); cancel(); close(p.done) }()
	return nil
}

// Submit waits for admission. After acceptance the job belongs to the pool;
// canceling ctx no longer affects it.
func (p *Pool[T]) Submit(ctx context.Context, job T) error {
	return p.submit(ctx, job, true)
}

// TrySubmit returns ErrFull instead of waiting for queue space.
func (p *Pool[T]) TrySubmit(job T) error { return p.submit(context.Background(), job, false) }

func (p *Pool[T]) submit(ctx context.Context, job T, wait bool) error {
	p.mu.Lock()
	started, closed := p.cancel != nil, p.closed
	p.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if !started {
		return ErrNotStarted
	}
	// Reserve space before taking the shutdown lock. Sending under the lock
	// is then nonblocking, and Stop can safely close the queue.
	if wait {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.closing:
			return ErrClosed
		case p.slots <- struct{}{}:
		}
	} else {
		select {
		case p.slots <- struct{}{}:
		default:
			return ErrFull
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		<-p.slots
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		<-p.slots
		return err
	}
	p.jobs <- job
	return nil
}

// Stop closes admission and waits for workers. A deadline cancels active
// work and abandons queued jobs. Call Stop again to wait for late handlers.
func (p *Pool[T]) Stop(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.closing)
		if p.cancel == nil {
			close(p.done)
		} else if p.cfg.CancelOnStop || ctx.Err() != nil {
			p.cancel()
		}
		close(p.jobs)
	}
	cancel := p.cancel
	p.mu.Unlock()
	select {
	case <-p.done:
		return nil
	default:
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		return ctx.Err()
	}
}
