// Package cleanup manages partial resource acquisition within a component.
// The acquiring goroutine owns the stack until it transfers cleanup to Stop.
package cleanup

import (
	"context"
	"errors"
	"sync"
)

// Stack holds cleanup actions in acquisition order. Its zero value is ready
// to use. Do not copy a populated stack or access it concurrently.
type Stack struct {
	actions []func(context.Context) error
}

// Add registers a Close-style function. It runs even if the context expires.
func (s *Stack) Add(close func() error) {
	if close == nil {
		panic("cleanup: nil close")
	}
	s.AddContext(func(context.Context) error { return close() })
}

// AddContext registers a function that receives the cleanup context.
// It should respect cancellation and must not panic.
func (s *Stack) AddContext(stop func(context.Context) error) {
	if stop == nil {
		panic("cleanup: nil stop")
	}
	s.actions = append(s.actions, stop)
}

// Rollback empties the stack, runs all actions in reverse order and joins
// errors. A deadline is cooperative; it does not skip remaining releases.
func (s *Stack) Rollback(ctx context.Context) error {
	actions := s.actions
	s.actions = nil
	var errs []error
	for i := len(actions) - 1; i >= 0; i-- {
		if err := actions[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Commit transfers all current actions to a concurrency-safe cleanup function
// and empties s. The first call supplies the context; later calls wait for
// that call and return its result. Failed actions are never retried.
func (s *Stack) Commit() func(context.Context) error {
	owned := *s
	s.actions = nil
	var once sync.Once
	var err error
	return func(ctx context.Context) error {
		once.Do(func() { err = owned.Rollback(ctx) })
		return err
	}
}
