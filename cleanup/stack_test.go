package cleanup_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/scotthaleen/go-toolbelt/cleanup"
)

func ExampleStack_Commit() {
	var resources cleanup.Stack
	defer resources.Rollback(context.Background())
	resources.Add(func() error { fmt.Println("close database"); return nil })
	resources.Add(func() error { fmt.Println("stop consumer"); return nil })
	stop := resources.Commit()
	_ = stop(context.Background())
	// Output:
	// stop consumer
	// close database
}

func TestRollback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var s cleanup.Stack
	var order []string
	fail := errors.New("close")
	s.Add(func() error { order = append(order, "provider"); return fail })
	s.AddContext(func(c context.Context) error { order = append(order, "consumer"); return c.Err() })
	err := s.Rollback(ctx)
	if !errors.Is(err, fail) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s.Rollback(ctx) != nil || !slices.Equal(order, []string{"consumer", "provider"}) {
		t.Fatal(order)
	}
}

func TestCommit(t *testing.T) {
	var s cleanup.Stack
	count := 0
	fail := errors.New("stop")
	s.Add(func() error { count++; return fail })
	stop := s.Commit()
	if s.Rollback(t.Context()) != nil || count != 0 {
		t.Fatal("rollback after transfer")
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if !errors.Is(stop(t.Context()), fail) {
				t.Error("lost error")
			}
		})
	}
	wg.Wait()
	if count != 1 {
		t.Fatal(count)
	}
}

func FuzzReverseRelease(f *testing.F) {
	f.Add(uint8(7), true)
	f.Add(uint8(0), false)
	f.Fuzz(func(t *testing.T, n uint8, commit bool) {
		var s cleanup.Stack
		remaining := int(n)
		for i := range int(n) {
			s.Add(func() error {
				remaining--
				if remaining != i {
					t.Fatalf("released %d, expected %d", i, remaining)
				}
				return nil
			})
		}
		if commit {
			stop := s.Commit()
			_ = stop(t.Context())
			_ = stop(t.Context())
		}
		_ = s.Rollback(t.Context())
		if remaining != 0 {
			t.Fatal(remaining)
		}
	})
}
