package diagnostics_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/diagnostics"
	"github.com/scotthaleen/go-toolbelt/health"
)

func TestLifecycle(t *testing.T) {
	var d diagnostics.Recorder
	failure := errors.New("private database details")
	a := app.New(t.Context(), app.WithObserver(d.Observe),
		app.WithComponent(app.NewComponent(app.WithName("store"))),
		app.WithComponent(app.NewComponent(app.WithName("api"), app.WithOnStart(func(context.Context) error { return failure }))))
	if err := a.Start(t.Context()); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	report := d.Snapshot("1.0", nil)
	if len(report.Components) != 2 || report.Components[0].Name != "api" || !report.Components[0].Failed || report.Components[1].Phase != app.PhaseStop {
		t.Fatal(report)
	}
	data, err := json.Marshal(report)
	if err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatal(string(data), err)
	}
}

func TestSnapshot(t *testing.T) {
	var d diagnostics.Recorder
	d.Observe(app.Event{Component: "store", Phase: app.PhaseStart, Duration: time.Second})
	h := health.Report{Status: health.Unhealthy, Checks: []health.Result{{Name: "db", Status: health.Unhealthy, Err: errors.New("private")}}}
	out := d.Snapshot("1.0", &h)
	if out.Health.Checks[0].Err != nil || h.Checks[0].Err == nil {
		t.Fatal("error retention or input mutation")
	}
	h.Checks[0].Name = "changed"
	d.Observe(app.Event{Component: "store", Phase: app.PhaseStop})
	if out.Components[0].Phase != app.PhaseStart || out.Health.Checks[0].Name != "db" {
		t.Fatal("snapshot changed")
	}
	data, err := json.Marshal(out)
	const want = `{"schema_version":1,"version":"1.0","components":[{"name":"store","phase":"start","duration_ns":1000000000,"failed":false}],"health":{"status":"unhealthy","checks":[{"name":"db","status":"unhealthy","optional":false,"duration_ns":0}]}}`
	if err != nil || string(data) != want {
		t.Fatal(string(data), err)
	}
}

func TestConcurrentObservation(t *testing.T) {
	var d diagnostics.Recorder
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			d.Observe(app.Event{Component: fmt.Sprint(i % 8), Phase: app.PhaseStart})
			_ = d.Snapshot("dev", nil)
		})
	}
	wg.Wait()
	if got := len(d.Snapshot("dev", nil).Components); got != 8 {
		t.Fatal(got)
	}
}
