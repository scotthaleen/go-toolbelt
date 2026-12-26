// Package replay records sequential interactions within independent executions
// and replays them in memory. It is experimental. It does not reproduce timing,
// synchronization between executions, or shared mutable state.
package replay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"unicode/utf8"
)

var (
	// ErrDiverged indicates a mismatch, unexpected call or unused interaction.
	ErrDiverged = errors.New("replay: execution diverged")
	// ErrRecorded stands in for an application error whose text was discarded.
	ErrRecorded = errors.New("replay: recorded failure")
	// ErrBusy indicates overlapping calls in one recording stream.
	ErrBusy = errors.New("replay: execution already recording")
	// ErrInvalid indicates invalid recording data or a non-JSON value.
	ErrInvalid = errors.New("replay: invalid recording or value")
)

type executionKey struct{}

// WithExecution selects an ordered stream. Use a distinct, non-sensitive ID
// for each concurrent workflow. The default stream has the empty ID.
func WithExecution(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, executionKey{}, id)
}

func execution(ctx context.Context) string {
	id, _ := ctx.Value(executionKey{}).(string)
	return id
}

type interaction struct {
	Kind      string          `json:"kind"`
	Operation string          `json:"operation"`
	Request   json.RawMessage `json:"request"`
	Response  json.RawMessage `json:"response,omitempty"`
	Failure   string          `json:"failure,omitempty"`
}

// Recording is an immutable snapshot. Use encoding/json to export it or
// load a trusted fixture. Import into a fresh value before creating players.
type Recording struct{ streams map[string][]interaction }

type document struct {
	Version int                      `json:"version"`
	Streams map[string][]interaction `json:"streams"`
}

func (r Recording) MarshalJSON() ([]byte, error) {
	streams := r.streams
	if streams == nil {
		streams = map[string][]interaction{}
	}
	return json.Marshal(document{Version: 1, Streams: streams})
}

func (r *Recording) UnmarshalJSON(data []byte) error {
	var doc document
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if !json.Valid(data) || d.Decode(&doc) != nil || doc.Version != 1 || doc.Streams == nil {
		return ErrInvalid
	}
	for _, stream := range doc.Streams {
		if len(stream) == 0 {
			return ErrInvalid
		}
		for _, e := range stream {
			if (e.Kind != "call" && e.Kind != "http") || e.Operation == "" || len(e.Request) == 0 {
				return ErrInvalid
			}
			switch e.Failure {
			case "":
				if len(e.Response) == 0 {
					return ErrInvalid
				}
			case "error", "canceled", "deadline":
				if len(e.Response) != 0 {
					return ErrInvalid
				}
			default:
				return ErrInvalid
			}
			if e.Kind == "http" && !validHTTP(e) {
				return ErrInvalid
			}
		}
	}
	r.streams = doc.Streams
	return nil
}

// Recorder owns an in-memory history. Its zero value is ready for use.
type Recorder struct {
	mu      sync.Mutex
	streams map[string][]interaction
	active  map[string]bool
}

// NewRecorder creates an empty recorder.
func NewRecorder() *Recorder { return &Recorder{} }

// Recording snapshots completed calls only. Join callers before taking the
// final snapshot. Later recordings never mutate previously returned snapshots.
func (r *Recorder) Recording() Recording {
	r.mu.Lock()
	defer r.mu.Unlock()
	streams := make(map[string][]interaction, len(r.streams))
	for id, s := range r.streams {
		streams[id] = slices.Clone(s)
	}
	return Recording{streams}
}

// Record executes fn once. Requests and successful results are stored as JSON.
// Pass sanitized types: all JSON-visible fields are retained. Failure text and
// partial results are discarded. A recording error after fn returns does not
// undo side effects.
func Record[Q, R any](ctx context.Context, r *Recorder, operation string, request Q, fn func(context.Context, Q) (R, error)) (R, error) {
	return record(ctx, r, "call", operation, request, fn)
}

func record[Q, R any](ctx context.Context, r *Recorder, kind, operation string, request Q, fn func(context.Context, Q) (R, error)) (R, error) {
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	id := execution(ctx)
	if operation == "" || fn == nil || !utf8.ValidString(operation) || !utf8.ValidString(id) {
		return zero, ErrInvalid
	}
	r.mu.Lock()
	if r.active[id] {
		r.mu.Unlock()
		return zero, ErrBusy
	}
	if r.active == nil {
		r.active = make(map[string]bool)
		r.streams = make(map[string][]interaction)
	}
	r.active[id] = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.active, id)
		r.mu.Unlock()
	}()

	req, err := json.Marshal(request)
	if err != nil {
		return zero, ErrInvalid
	}
	e := interaction{Kind: kind, Operation: operation, Request: req}
	result, callErr := fn(ctx, request)
	switch {
	case kind == "http" && callErr == ErrInvalid:
		return zero, ErrInvalid
	case callErr == nil:
		e.Response, err = json.Marshal(result)
		if err != nil {
			return result, ErrInvalid
		}
	case errors.Is(callErr, context.Canceled):
		e.Failure = "canceled"
	case errors.Is(callErr, context.DeadlineExceeded):
		e.Failure = "deadline"
	default:
		e.Failure = "error"
	}
	r.mu.Lock()
	r.streams[id] = append(r.streams[id], e)
	r.mu.Unlock()
	return result, callErr
}

// Player tracks consumption independently of the snapshot and other players.
// Use one sequential caller per execution ID. Independent streams can run concurrently.
type Player struct {
	mu        sync.Mutex
	remaining map[string][]interaction
	first     error
}

// NewPlayer starts every stream at its first interaction.
func NewPlayer(r Recording) *Player { return &Player{remaining: maps.Clone(r.streams)} }

// Replay matches the next typed call by operation and encoded JSON request.
// It never invokes live code. Arbitrary failures return ErrRecorded; context
// cancellation and deadline errors retain their standard sentinels.
func Replay[R, Q any](ctx context.Context, p *Player, operation string, request Q) (R, error) {
	return play[R](ctx, p, "call", operation, request)
}

func play[R, Q any](ctx context.Context, p *Player, kind, operation string, request Q) (R, error) {
	var zero R
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	req, err := json.Marshal(request)
	if err != nil {
		return zero, ErrInvalid
	}
	id := execution(ctx)
	p.mu.Lock()
	stream := p.remaining[id]
	if len(stream) == 0 {
		err = p.fail(id, "unexpected call")
		p.mu.Unlock()
		return zero, err
	}
	e := stream[0]
	var compact bytes.Buffer
	if e.Kind != kind || e.Operation != operation || json.Compact(&compact, e.Request) != nil || !bytes.Equal(req, compact.Bytes()) {
		err = p.fail(id, "operation or request mismatch")
		p.mu.Unlock()
		return zero, err
	}
	p.remaining[id] = stream[1:]
	p.mu.Unlock()
	switch e.Failure {
	case "error":
		return zero, ErrRecorded
	case "canceled":
		return zero, context.Canceled
	case "deadline":
		return zero, context.DeadlineExceeded
	}
	var result R
	if json.Unmarshal(e.Response, &result) != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		return zero, p.fail(id, "incompatible response")
	}
	return result, nil
}

// fail records the first mismatch even if the caller ignores the returned error.
// The caller holds p.mu. Never include request or response contents in errors.
func (p *Player) fail(id, reason string) error {
	err := fmt.Errorf("%w: execution %q: %s", ErrDiverged, id, reason)
	if p.first == nil {
		p.first = err
	}
	return err
}

// Verify reports the first divergence or remaining unused interactions.
// Call it after all replay goroutines have returned.
func (p *Player) Verify() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.first != nil {
		return p.first
	}
	n := 0
	for _, s := range p.remaining {
		n += len(s)
	}
	if n != 0 {
		return fmt.Errorf("%w: %d unused interactions", ErrDiverged, n)
	}
	return nil
}
