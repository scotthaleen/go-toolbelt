package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/scotthaleen/go-toolbelt/replay"
)

func TestHTTPOffline(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "private")
		io.WriteString(w, `{"stock":7,"internal":"private"}`)
	}))
	defer s.Close()
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.URL+"/private?key=private", nil)
	req.Header.Set("Authorization", "private")
	r := replay.NewRecorder()
	filter := func(data []byte) ([]byte, error) {
		var item struct {
			Stock int `json:"stock"`
		}
		if err := json.Unmarshal(data, &item); err != nil {
			return nil, err
		}
		clear(data)
		return json.Marshal(item)
	}
	live := &http.Client{Transport: r.HTTP(nil, replay.WithResponseBody(filter))}
	res, err := live.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || !bytes.Contains(body, []byte("private")) {
		t.Fatal("changed live response")
	}
	s.Close()
	data, err := json.Marshal(r.Recording())
	if err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatal("sensitive request data in recording")
	}
	p := replay.NewPlayer(roundTrip(t, r.Recording()))
	offline := &http.Client{Transport: p.HTTP()}
	res, err = offline.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || string(body) != `{"stock":7}` || len(res.Header) != 0 || p.Verify() != nil {
		t.Fatal(string(body), err)
	}
	if _, err := offline.Do(req); !errors.Is(err, replay.ErrDiverged) {
		t.Fatal("unexpected network fallback", err)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMixedSequence(t *testing.T) {
	r := replay.NewRecorder()
	ctx := t.Context()
	_, err := replay.Record(ctx, r, "GET", 1, func(context.Context, int) (int, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://example.invalid/item", nil)
	live := r.HTTP(transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("secret"))}, nil
	}))
	res, err := live.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	p := replay.NewPlayer(roundTrip(t, r.Recording()))
	if _, err := p.HTTP().RoundTrip(req); !errors.Is(err, replay.ErrDiverged) {
		t.Fatal("out of sequence")
	}
	p = replay.NewPlayer(r.Recording())
	if _, err := replay.Replay[int](ctx, p, "GET", 1); err != nil {
		t.Fatal(err)
	}
	res, err = p.HTTP().RoundTrip(req)
	if err != nil || res.StatusCode != 503 {
		t.Fatal(err)
	}
	_, err = io.ReadAll(res.Body)
	res.Body.Close()
	if err != replay.ErrBodyOmitted || p.Verify() != nil {
		t.Fatal(err)
	}
}

func TestHTTPRejectsUnsafeCapture(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.invalid/", nil)
	for _, size := range []int{1, 1<<20 + 1} {
		r := replay.NewRecorder()
		rt := r.HTTP(transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", size)))}, nil
		}), replay.WithResponseBody(func([]byte) ([]byte, error) { return nil, errors.New("private") }))
		if _, err := rt.RoundTrip(req); err != replay.ErrInvalid {
			t.Fatal(err)
		}
		if err := replay.NewPlayer(r.Recording()).Verify(); err != nil {
			t.Fatal(err)
		}
	}
	post, _ := http.NewRequest("POST", "https://example.invalid/", strings.NewReader("private"))
	if _, err := replay.NewRecorder().HTTP(nil).RoundTrip(post); err != replay.ErrInvalid {
		t.Fatal(err)
	}
}
