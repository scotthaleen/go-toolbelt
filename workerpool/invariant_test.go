package workerpool_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/scotthaleen/go-toolbelt/workerpool"
)

func FuzzDrain(f *testing.F) {
	f.Add(uint8(2), uint8(1), uint8(12))
	f.Fuzz(func(t *testing.T, w, q, n uint8) {
		cfg := workerpool.Config{Workers: 1 + int(w%8), QueueSize: 1 + int(q%16)}
		seen := make([]atomic.Int32, int(n))
		var active atomic.Int32
		p, err := workerpool.New(cfg, func(ctx context.Context, id int) {
			if active.Add(1) > int32(cfg.Workers) {
				t.Error("concurrency limit exceeded")
			}
			seen[id].Add(1)
			active.Add(-1)
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		for i := range seen {
			if err := p.Submit(t.Context(), i); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if p.TrySubmit(0) != workerpool.ErrClosed || active.Load() != 0 {
			t.Fatal("pool still active")
		}
		for i := range seen {
			if seen[i].Load() != 1 {
				t.Fatal("unexpected delivery count", i, seen[i].Load())
			}
		}
	})
}
