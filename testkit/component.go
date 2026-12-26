// Package testkit exercises lifecycle contracts for go-app providers.
package testkit

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/scotthaleen/go-app"
	"go.uber.org/goleak"
)

// Option customizes TestComponent.
type (
	Option func(*config)
	config struct {
		deps     []app.Option
		released func(*testing.T, app.Provider)
		leaks    bool
	}
)

// WithDependencies supplies registry options such as app.WithDependency.
func WithDependencies(opts ...app.Option) Option {
	return func(c *config) { c.deps = append(c.deps, opts...) }
}

// WithReleased checks resource-specific postconditions after each case
// that started the provider.
func WithReleased(check func(*testing.T, app.Provider)) Option {
	return func(c *config) { c.released = check }
}

// WithLeakCheck checks for surviving goroutines. Use only in serial tests
// outside synctest bubbles, without unrelated background activity.
func WithLeakCheck() Option { return func(c *config) { c.leaks = true } }

// TestComponent requires a fresh, unstarted provider per case. The provider
// must tolerate repeated Stop and retry after a shutdown deadline. The
// five-second budgets are cooperative: callbacks must respect their contexts.
func TestComponent(t *testing.T, newProvider func() app.Provider, opts ...Option) {
	t.Helper()
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}
	for _, scenario := range []string{"shutdown", "canceled-start", "rollback", "expired-stop"} {
		t.Run(scenario, func(t *testing.T) {
			if cfg.leaks {
				before := goleak.IgnoreCurrent()
				t.Cleanup(func() { goleak.VerifyNone(t, before) })
			}
			p := newProvider()
			c := p.Component()
			var started atomic.Int32
			stops := 0
			probe := app.NewComponent(app.WithName(c.Name()), app.WithOnStart(func(ctx context.Context) error { started.Add(1); return c.OnStart(ctx) }), app.WithOnStop(func(ctx context.Context) error {
				stops++
				err := c.OnStop(ctx)
				if err != nil {
					t.Errorf("stop %s: %v", c.Name(), err)
				}
				return err
			}))
			settings := append([]app.Option{}, cfg.deps...)
			settings = append(settings, app.WithSignalHandling(false), app.WithStartTimeout(5*time.Second), app.WithStopTimeout(5*time.Second), app.WithComponent(probe))
			failure := errors.New("testkit: downstream startup failed")
			if scenario == "rollback" {
				settings = append(settings, app.WithComponent(app.NewComponent(app.WithOnStart(func(context.Context) error { return failure }))))
			}
			a := app.New(t.Context(), settings...)
			closeApp := func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
				defer cancel()
				if err := a.Close(ctx); err != nil {
					t.Errorf("Close: %v", err)
				}
			}
			t.Cleanup(closeApp)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if scenario == "canceled-start" {
				cancel()
			}
			err := a.Start(ctx)
			starts := started.Load()
			switch scenario {
			case "canceled-start":
				if !errors.Is(err, context.Canceled) || starts != 0 || stops != 0 {
					t.Errorf("canceled startup: err=%v starts=%d stops=%d", err, starts, stops)
				}
				return
			case "rollback":
				if !errors.Is(err, failure) || stops != 1 {
					t.Fatalf("rollback: err=%v stops=%d", err, stops)
				}
			default:
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
			}
			if scenario == "expired-stop" {
				a.RequestShutdown()
				expired, end := context.WithDeadline(context.WithoutCancel(a.Context()), time.Now().Add(-time.Second))
				defer end()
				if err := c.OnStop(expired); err != nil && !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("expired stop: %v", err)
				}
			}
			closeApp()
			if starts != 1 || stops != 1 {
				t.Errorf("starts=%d stops=%d, want one each", starts, stops)
			}
			if scenario == "shutdown" {
				retry, end := context.WithTimeout(context.WithoutCancel(a.Context()), 5*time.Second)
				defer end()
				if err := c.OnStop(retry); err != nil {
					t.Errorf("repeat stop: %v", err)
				}
			}
			if cfg.released != nil {
				cfg.released(t, p)
			}
		})
	}
}
