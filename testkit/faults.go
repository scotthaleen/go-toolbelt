package testkit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// FailWriter accepts the first n bytes and fails all subsequent writes.
// A write spanning the limit returns the accepted prefix length and err.
// It is safe for concurrent use and retains no data.
func FailWriter(n int64, err error) io.Writer {
	if n < 0 || err == nil {
		panic("testkit: nonnegative byte limit and error required")
	}
	return &failingWriter{remaining: n, err: err}
}

type failingWriter struct {
	mu        sync.Mutex
	remaining int64
	err       error
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := min(w.remaining, int64(len(p)))
	w.remaining -= n
	if n < int64(len(p)) {
		return int(n), w.err
	}
	return len(p), nil
}

// HTTPStep matches one request. Empty Method and Path match any value.
// Path matches URL.Path without the query. Set either Err or StatusCode.
type HTTPStep struct {
	Method, Path string
	StatusCode   int
	Header       http.Header
	Body         string
	Err          error
}

// Script is an offline http.RoundTripper. Calls consume steps in arrival
// order; use separate scripts for independent concurrent workflows.
type Script struct {
	mu       sync.Mutex
	steps    []HTTPStep
	used     int
	mismatch error
}

// ScriptedTransport copies a sequence of responses and transport failures.
// Invalid step definitions panic at test setup.
func ScriptedTransport(steps ...HTTPStep) *Script {
	s := &Script{steps: append([]HTTPStep(nil), steps...)}
	for i, v := range s.steps {
		if v.Err == nil && (v.StatusCode < 200 || v.StatusCode > 599) || v.Err != nil && (v.StatusCode != 0 || len(v.Header) > 0 || v.Body != "") {
			panic(fmt.Sprintf("testkit: invalid HTTP step %d", i+1))
		}
		s.steps[i].Header = v.Header.Clone()
	}
	return s
}

// RoundTrip closes the request body without reading it. A pre-canceled
// request consumes no step. Mismatches never contact a live endpoint.
func (s *Script) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	if s.mismatch != nil {
		return nil, s.mismatch
	}
	if s.used == len(s.steps) {
		s.mismatch = errors.New("testkit: unexpected HTTP request after final step")
		return nil, s.mismatch
	}
	step := s.steps[s.used]
	if step.Method != "" && step.Method != req.Method || step.Path != "" && step.Path != req.URL.Path {
		s.mismatch = fmt.Errorf("testkit: HTTP request differs at step %d", s.used+1)
		return nil, s.mismatch
	}
	s.used++
	if step.Err != nil {
		return nil, step.Err
	}
	h := step.Header.Clone()
	if h == nil {
		h = make(http.Header)
	}
	res := &http.Response{
		StatusCode: step.StatusCode, Status: fmt.Sprintf("%d %s", step.StatusCode, http.StatusText(step.StatusCode)),
		Header: h, Request: req, Body: http.NoBody,
	}
	if req.Method != "HEAD" && step.StatusCode != 204 && step.StatusCode != 304 && step.Body != "" {
		res.Body = io.NopCloser(bytes.NewBufferString(step.Body))
		res.ContentLength = int64(len(step.Body))
	}
	return res, nil
}

// Verify returns the first request mismatch or the number of unused steps.
func (s *Script) Verify() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mismatch != nil {
		return s.mismatch
	}
	if n := len(s.steps) - s.used; n != 0 {
		return fmt.Errorf("testkit: %d unused HTTP steps", n)
	}
	return nil
}
