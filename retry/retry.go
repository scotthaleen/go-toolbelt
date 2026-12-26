// Package retry provides bounded retries for operations safe to repeat.
package retry

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// Backoff doubles Initial up to Max. Zero durations default to 100ms and
// 30s. Jitter selects a random delay from zero to the computed cap.
type Backoff struct {
	Initial, Max time.Duration
	Jitter       bool
}

// Validate checks bounds after applying defaults.
func (b Backoff) Validate() error {
	b = b.defaults()
	if b.Initial < 0 || b.Max < b.Initial {
		return errors.New("retry: expected 0 < initial <= max")
	}
	return nil
}

func (b Backoff) defaults() Backoff {
	if b.Initial == 0 {
		b.Initial = 100 * time.Millisecond
	}
	if b.Max == 0 {
		b.Max = 30 * time.Second
	}
	return b
}

// Wait delays the next attempt. The first retry is numbered one.
func (b Backoff) Wait(ctx context.Context, n int) error {
	if n < 1 {
		return errors.New("retry: retry number must be positive")
	}
	if err := b.Validate(); err != nil {
		return err
	}
	b = b.defaults()
	d := b.Initial
	for n > 1 && d < b.Max {
		if d > b.Max/2 {
			d = b.Max
			break
		}
		d *= 2
		n--
	}
	if b.Jitter {
		d = time.Duration(rand.Int64N(int64(d)))
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

// Policy limits total attempts, including the first call. A nil RetryIf
// retries every error while the parent context remains active.
type Policy struct {
	Attempts int
	Backoff  Backoff
	RetryIf  func(error) bool
}

// Do runs fn sequentially until success, cancellation, a rejected error or
// exhaustion. On exhaustion it returns the last operation error unchanged.
func Do(ctx context.Context, p Policy, fn func(context.Context) error) error {
	if p.Attempts < 1 || fn == nil {
		return errors.New("retry: positive attempts and operation required")
	}
	if err := p.Backoff.Validate(); err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn(ctx)
		if err == nil || attempt == p.Attempts || p.RetryIf != nil && !p.RetryIf(err) {
			return err
		}
		if err := p.Backoff.Wait(ctx, attempt); err != nil {
			return err
		}
	}
}
