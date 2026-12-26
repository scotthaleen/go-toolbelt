package eventbus

import (
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
)

const defaultBufferSize = 32

// Publisher is a small injectable sink for in-process events.
type Publisher[T any] func(T)

// NoopPublisher returns a publisher that drops every event.
func NoopPublisher[T any]() Publisher[T] {
	return func(T) {}
}

// BrokerPublisher adapts a Broker to a Publisher.
func BrokerPublisher[T any](b *Broker[T]) Publisher[T] {
	if b == nil {
		return NoopPublisher[T]()
	}
	return b.Publish
}

// JSONPublisher writes each event as one JSON object per line.
func JSONPublisher[T any](w io.Writer) Publisher[T] {
	return JSONPublisherWithError[T](w, nil)
}

// JSONPublisherWithError reports encoding and write failures synchronously.
// The callback runs outside the writer lock and may be called concurrently.
// A nil writer drops events; a nil callback ignores errors.
func JSONPublisherWithError[T any](w io.Writer, onError func(error)) Publisher[T] {
	if w == nil {
		return NoopPublisher[T]()
	}
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	encode := func(evt T) error {
		mu.Lock()
		defer mu.Unlock()
		return enc.Encode(evt)
	}
	return func(evt T) {
		if err := encode(evt); err != nil && onError != nil {
			onError(err)
		}
	}
}

// Stats counts publications once per Publish call and deliveries and drops
// once per subscriber. Delivered means enqueued, not processed.
type Stats struct {
	Published, Delivered, Dropped uint64
	Subscribers                   int
}

// Broker fan-outs events to in-process subscribers.
//
// Publishing is best-effort: slow subscribers drop events rather than blocking
// the publisher.
type Broker[T any] struct {
	mu                            sync.RWMutex
	subscribers                   map[chan T]struct{}
	published, delivered, dropped atomic.Uint64
}

// Stats returns a consistent snapshot of lifetime totals and active subscribers.
func (b *Broker[T]) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Stats{Published: b.published.Load(), Delivered: b.delivered.Load(), Dropped: b.dropped.Load(), Subscribers: len(b.subscribers)}
}

func NewBroker[T any]() *Broker[T] {
	return &Broker[T]{subscribers: map[chan T]struct{}{}}
}

func (b *Broker[T]) Publish(evt T) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var delivered uint64
	for ch := range b.subscribers {
		select {
		case ch <- evt:
			delivered++
		default:
		}
	}
	b.published.Add(1)
	b.delivered.Add(delivered)
	b.dropped.Add(uint64(len(b.subscribers)) - delivered)
}

// Subscribe returns a channel of published events and an unsubscribe function.
// The unsubscribe function is safe to call more than once.
func (b *Broker[T]) Subscribe(size int) (<-chan T, func()) {
	if size <= 0 {
		size = defaultBufferSize
	}
	ch := make(chan T, size)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subscribers, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
}
