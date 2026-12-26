package health_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/scotthaleen/go-toolbelt/health"
	"go.uber.org/goleak"
)

func TestReportAndHandler(t *testing.T) {
	for _, optional := range []bool{true, false} {
		failure := errors.New("private error")
		r, err := health.New(2, health.Check{Name: "private dependency", Optional: optional, Run: func(context.Context) error { return failure }},
			health.Check{Name: "ok", Run: func(context.Context) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		report := r.Check(t.Context())
		if report.Ready() != optional || report.Checks[0].Err != failure || report.Checks[1].Status != health.Healthy {
			t.Fatal(report)
		}
		data, err := json.Marshal(report)
		if err != nil || strings.Contains(string(data), failure.Error()) {
			t.Fatal(string(data), err)
		}
		w := httptest.NewRecorder()
		r.Handler(time.Second).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		code, status := 503, "unhealthy"
		if optional {
			code, status = 200, "degraded"
		}
		if w.Code != code || w.Body.String() != `{"status":"`+status+`"}`+"\n" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestLimits(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	synctest.Test(t, func(t *testing.T) {
		var active, peak atomic.Int32
		probe := func(ctx context.Context) error {
			n := active.Add(1)
			defer active.Add(-1)
			for v := peak.Load(); v < n && !peak.CompareAndSwap(v, n); v = peak.Load() {
			}
			<-ctx.Done()
			return nil
		}
		r, err := health.New(2, health.Check{Name: "a", Run: probe}, health.Check{Name: "b", Run: probe}, health.Check{Name: "c", Run: probe})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				report := r.Check(t.Context())
				for _, check := range report.Checks {
					if check.Err != context.DeadlineExceeded || check.Duration != time.Second {
						t.Error(check)
					}
				}
			})
		}
		wg.Wait()
		if peak.Load() != 2 || active.Load() != 0 {
			t.Fatal(peak.Load(), active.Load())
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if report := r.Check(ctx); report.Ready() || report.Checks[0].Err != context.Canceled {
			t.Fatal(report)
		}
	})
}

func TestValidation(t *testing.T) {
	c := health.Check{Name: "one", Run: func(context.Context) error { return nil }}
	if _, err := health.New(1, c, c); err == nil {
		t.Fatal("accepted duplicate")
	}
	if _, err := health.New(0, c); err == nil {
		t.Fatal("accepted zero limit")
	}
	if _, err := health.New(1); err == nil {
		t.Fatal("accepted empty checks")
	}
}
