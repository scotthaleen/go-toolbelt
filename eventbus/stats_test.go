package eventbus

import (
	"errors"
	"io"
	"sync"
	"testing"
)

func TestStatsFanout(t *testing.T) {
	b := NewBroker[int]()
	b.Publish(0)
	_, off := b.Subscribe(1)
	_, stop := b.Subscribe(2)
	defer stop()
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() { b.Publish(i) })
	}
	wg.Wait()
	off()
	if got := b.Stats(); got != (Stats{Published: 101, Delivered: 3, Dropped: 197, Subscribers: 1}) {
		t.Fatal(got)
	}
}

func TestJSONErrorCallback(t *testing.T) {
	var got error
	publish := JSONPublisherWithError[any](io.Discard, func(err error) { got = err })
	publish(make(chan int))
	if got == nil {
		t.Fatal("missing encoding error")
	}
	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	JSONPublisherWithError[int](w, func(err error) { got = err })(1)
	if !errors.Is(got, io.ErrClosedPipe) {
		t.Fatal(got)
	}
}
