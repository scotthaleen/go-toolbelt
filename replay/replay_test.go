package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/scotthaleen/go-toolbelt/replay"
)

func ExampleRecord() {
	ctx := replay.WithExecution(context.Background(), "order-17")
	r := replay.NewRecorder()
	stock, err := replay.Record(ctx, r, "stock", 42, func(context.Context, int) (int, error) { return 7, nil })
	if err != nil {
		panic(err)
	}
	p := replay.NewPlayer(r.Recording())
	again, err := replay.Replay[int](ctx, p, "stock", 42)
	fmt.Println(stock, again, err, p.Verify())
	// Output: 7 7 <nil> <nil>
}

func roundTrip(t *testing.T, r replay.Recording) replay.Recording {
	t.Helper()
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var restored replay.Recording
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	return restored
}

func TestIndependentStreams(t *testing.T) {
	const n = 24
	r := replay.NewRecorder()
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			ctx := replay.WithExecution(t.Context(), strconv.Itoa(i))
			for j := range 3 {
				_, err := replay.Record(ctx, r, "lookup", map[string]int{"item": 42, "order": 17}, func(context.Context, map[string]int) (int, error) { return i*10 + j, nil })
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	snapshot := roundTrip(t, r.Recording())
	for range 2 {
		p := replay.NewPlayer(snapshot)
		for i := n - 1; i >= 0; i-- {
			wg.Go(func() {
				ctx := replay.WithExecution(t.Context(), strconv.Itoa(i))
				for j := range 3 {
					got, err := replay.Replay[int](ctx, p, "lookup", map[string]int{"order": 17, "item": 42})
					if err != nil || got != i*10+j {
						t.Errorf("stream %d step %d: %d %v", i, j, got, err)
					}
				}
			})
		}
		wg.Wait()
		if err := p.Verify(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOverlapAndSnapshots(t *testing.T) {
	r := replay.NewRecorder()
	ctx := t.Context()
	b := []byte("before")
	fn := func(context.Context, int) ([]byte, error) { return b, nil }
	_, err := replay.Record(ctx, r, "read", 1, fn)
	if err != nil {
		t.Fatal(err)
	}
	b[0] = 'X'
	snapshot := r.Recording()
	_, err = replay.Record(ctx, r, "outer", 2, func(ctx context.Context, i int) (int, error) {
		if _, err := replay.Record(ctx, r, "nested", 1, fn); !errors.Is(err, replay.ErrBusy) {
			t.Fatal(err)
		}
		return i, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p := replay.NewPlayer(snapshot)
	got, err := replay.Replay[[]byte](ctx, p, "read", 1)
	if err != nil || string(got) != "before" || p.Verify() != nil {
		t.Fatal(string(got), err, p.Verify())
	}
}

func TestDivergence(t *testing.T) {
	r := replay.NewRecorder()
	ctx := t.Context()
	_, err := replay.Record(ctx, r, "read", 1, func(context.Context, int) (int, error) { return 2, nil })
	if err != nil {
		t.Fatal(err)
	}
	p := replay.NewPlayer(r.Recording())
	if !errors.Is(p.Verify(), replay.ErrDiverged) {
		t.Fatal("missed unused interaction")
	}
	if _, err := replay.Replay[int](ctx, p, "read", 3); !errors.Is(err, replay.ErrDiverged) {
		t.Fatal(err)
	}
	if got, err := replay.Replay[int](ctx, p, "read", 1); got != 2 || err != nil {
		t.Fatal("mismatch consumed entry")
	}
	if !errors.Is(p.Verify(), replay.ErrDiverged) {
		t.Fatal("lost earlier error")
	}
	if _, err := replay.Replay[int](ctx, p, "read", 1); !errors.Is(err, replay.ErrDiverged) {
		t.Fatal(err)
	}
	p = replay.NewPlayer(r.Recording())
	if _, err := replay.Replay[string](ctx, p, "read", 1); !errors.Is(err, replay.ErrDiverged) {
		t.Fatal(err)
	}
}

func TestFailurePrivacyAndCancellation(t *testing.T) {
	r := replay.NewRecorder()
	for _, cause := range []error{errors.New("private"), context.Canceled, context.DeadlineExceeded} {
		_, err := replay.Record(t.Context(), r, "call", 1, func(context.Context, int) (string, error) { return "private", cause })
		if err != cause {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(r.Recording())
	if err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatal("failure leaked")
	}
	p := replay.NewPlayer(roundTrip(t, r.Recording()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := replay.Replay[string](ctx, p, "call", 1); err != context.Canceled {
		t.Fatal(err)
	}
	for _, want := range []error{replay.ErrRecorded, context.Canceled, context.DeadlineExceeded} {
		if _, err := replay.Replay[string](t.Context(), p, "call", 1); err != want {
			t.Fatal(err)
		}
	}
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidData(t *testing.T) {
	for _, data := range []string{`{}`, `{"version":2,"streams":{}}`, `{"version":1,"streams":{"x":[]}}`, `{"version":1,"streams":{"x":[{"kind":"http","operation":"GET","request":"bad","response":{}}]}}`} {
		var r replay.Recording
		if !errors.Is(json.Unmarshal([]byte(data), &r), replay.ErrInvalid) {
			t.Fatal(data)
		}
	}
	r := replay.NewRecorder()
	_, err := replay.Record(t.Context(), r, "bad", make(chan int), func(context.Context, chan int) (int, error) { t.Fatal("called"); return 0, nil })
	if err != replay.ErrInvalid {
		t.Fatal(err)
	}
}
