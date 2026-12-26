package retry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/scotthaleen/go-toolbelt/retry"
)

func FuzzAttemptBound(f *testing.F) {
	f.Add(uint8(3), uint8(2))
	f.Add(uint8(1), uint8(3))
	f.Fuzz(func(t *testing.T, limit, failures uint8) {
		p := retry.Policy{Attempts: 1 + int(limit%16), Backoff: retry.Backoff{Initial: time.Nanosecond, Max: time.Nanosecond}}
		calls := 0
		fail := errors.New("temporary")
		err := retry.Do(t.Context(), p, func(context.Context) error {
			calls++
			if calls <= int(failures) {
				return fail
			}
			return nil
		})
		if calls != min(p.Attempts, int(failures)+1) || errors.Is(err, fail) != (int(failures) >= p.Attempts) {
			t.Fatal(calls, err)
		}
	})
}
