package replay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ErrBodyOmitted is returned when reading a response body omitted by policy.
var ErrBodyOmitted = errors.New("replay: HTTP body was not recorded")

const maxBody = 1 << 20

type httpResult struct {
	Status  int    `json:"status"`
	Body    []byte `json:"body,omitempty"`
	Omitted bool   `json:"omitted,omitempty"`
}

func validHTTP(e interaction) bool {
	if e.Operation != "GET" && e.Operation != "HEAD" {
		return false
	}
	var key string
	if json.Unmarshal(e.Request, &key) != nil || len(key) != 64 {
		return false
	}
	if _, err := hex.DecodeString(key); err != nil {
		return false
	}
	if e.Failure != "" {
		return true
	}
	var res httpResult
	return json.Unmarshal(e.Response, &res) == nil && res.Status >= 200 && res.Status <= 599 && len(res.Body) <= maxBody && (!res.Omitted || len(res.Body) == 0)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func requestKey(req *http.Request) (string, error) {
	if req.Body != nil && req.Body != http.NoBody {
		req.Body.Close()
		return "", ErrInvalid
	}
	if req.URL == nil || req.URL.User != nil || req.Method != "GET" && req.Method != "HEAD" {
		return "", ErrInvalid
	}
	// Match the destination without writing literal URL parameters to disk.
	sum := sha256.Sum256([]byte(req.Host + "\x00" + req.URL.String()))
	return hex.EncodeToString(sum[:]), nil
}

// HTTPOption configures recording for a single transport.
type (
	HTTPOption func(*httpConfig)
	httpConfig struct{ filter func([]byte) ([]byte, error) }
)

// WithResponseBody opts into buffering and filtering bodies up to 1 MiB.
// Only the filter's output is stored; live callers receive the original bytes.
// A nil filter disables capture. The filter must be safe for concurrent calls.
func WithResponseBody(filter func([]byte) ([]byte, error)) HTTPOption {
	return func(c *httpConfig) { c.filter = filter }
}

// HTTP records bodyless GET and HEAD requests using next (nil means
// http.DefaultTransport). It matches method and a digest of host and URL.
// Headers are neither matched nor stored. Isolate header-dependent variants
// in distinct executions. By default only the response status is recorded.
func (r *Recorder) HTTP(next http.RoundTripper, opts ...HTTPOption) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	var cfg httpConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	return roundTrip(func(req *http.Request) (*http.Response, error) {
		key, err := requestKey(req)
		if err != nil {
			return nil, err
		}
		var live *http.Response
		_, err = record(req.Context(), r, "http", req.Method, key, func(_ context.Context, _ string) (httpResult, error) {
			res, err := next.RoundTrip(req)
			if err != nil {
				return httpResult{}, err
			}
			if res == nil || res.StatusCode < 200 || res.StatusCode > 599 {
				if res != nil && res.Body != nil {
					res.Body.Close()
				}
				return httpResult{}, ErrInvalid
			}
			live = res
			out := httpResult{Status: res.StatusCode}
			if req.Method == "HEAD" || res.Body == nil || res.Body == http.NoBody || res.StatusCode == 204 || res.StatusCode == 304 {
				return out, nil
			}
			if cfg.filter == nil {
				out.Omitted = true
				return out, nil
			}
			body, readErr := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
			res.Body.Close()
			if readErr != nil || len(body) > maxBody {
				return httpResult{}, ErrInvalid
			}
			filtered, filterErr := cfg.filter(bytes.Clone(body))
			if filterErr != nil || len(filtered) > maxBody {
				return httpResult{}, ErrInvalid
			}
			out.Body = filtered
			res.Body = io.NopCloser(bytes.NewReader(body))
			return out, nil
		})
		if err != nil {
			return nil, err
		}
		return live, nil
	})
}

type omittedBody struct{}

func (omittedBody) Read([]byte) (int, error) { return 0, ErrBodyOmitted }
func (omittedBody) Close() error             { return nil }

// HTTP returns an offline transport. It reconstructs status and any selected
// body, with empty headers. Unsupported requests never fall through to a network.
func (p *Player) HTTP() http.RoundTripper {
	return roundTrip(func(req *http.Request) (*http.Response, error) {
		key, err := requestKey(req)
		if err != nil {
			p.mu.Lock()
			defer p.mu.Unlock()
			return nil, p.fail(execution(req.Context()), "unsupported HTTP request")
		}
		out, err := play[httpResult](req.Context(), p, "http", req.Method, key)
		if err != nil {
			return nil, err
		}
		res := &http.Response{
			Request:       req,
			StatusCode:    out.Status,
			Status:        fmt.Sprintf("%d %s", out.Status, http.StatusText(out.Status)),
			Header:        make(http.Header),
			Body:          http.NoBody,
			ContentLength: int64(len(out.Body)),
		}
		if out.Omitted {
			res.Body = omittedBody{}
			res.ContentLength = -1
		} else if len(out.Body) > 0 {
			res.Body = io.NopCloser(bytes.NewReader(out.Body))
		}
		return res, nil
	})
}
