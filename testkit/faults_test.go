package testkit_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scotthaleen/go-toolbelt/retry"
	"github.com/scotthaleen/go-toolbelt/testkit"
)

func TestWriteLimit(t *testing.T) {
	w := testkit.FailWriter(5, io.ErrClosedPipe)
	for i, want := range []int{3, 2, 0} {
		n, err := io.WriteString(w, "abc")
		if n != want || i == 0 && err != nil || i > 0 && err != io.ErrClosedPipe {
			t.Fatal(n, err)
		}
	}
}

func TestOfflineRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := http.Header{"X-Test": {"original"}}
		s := testkit.ScriptedTransport(
			testkit.HTTPStep{Err: io.ErrUnexpectedEOF},
			testkit.HTTPStep{StatusCode: 503},
			testkit.HTTPStep{Method: "GET", Path: "/item", StatusCode: 200, Header: h, Body: "ok"},
		)
		h.Set("X-Test", "changed")
		client := http.Client{Transport: s}
		start := time.Now()
		err := retry.Do(t.Context(), retry.Policy{Attempts: 3}, func(ctx context.Context) error {
			req, _ := http.NewRequestWithContext(ctx, "GET", "https://example.invalid/item", nil)
			res, err := client.Do(req)
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return errors.New("retry")
			}
			b, err := io.ReadAll(res.Body)
			if string(b) != "ok" || res.Header.Get("X-Test") != "original" {
				t.Fatal(string(b), res.Header)
			}
			return err
		})
		if err != nil || s.Verify() != nil || time.Since(start) != 300*time.Millisecond {
			t.Fatal(err, s.Verify())
		}
	})
}

func TestVerifyScript(t *testing.T) {
	s := testkit.ScriptedTransport(testkit.HTTPStep{StatusCode: 200, Path: "/ok"})
	if s.Verify() == nil {
		t.Fatal("missed unused step")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://example.invalid/ok", nil)
	if _, err := s.RoundTrip(req); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := s.RoundTrip(req.WithContext(t.Context())); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RoundTrip(req.WithContext(t.Context())); err == nil || s.Verify() == nil {
		t.Fatal("missed extra request")
	}
	s = testkit.ScriptedTransport(testkit.HTTPStep{StatusCode: 200, Method: "POST"})
	if _, err := s.RoundTrip(req.WithContext(t.Context())); err == nil || s.Verify() == nil {
		t.Fatal("missed method mismatch")
	}
}
