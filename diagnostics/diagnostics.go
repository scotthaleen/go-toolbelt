// Package diagnostics summarizes completed go-app lifecycle callbacks for
// trusted local tools. It does not infer process state or probe dependencies.
package diagnostics

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/health"
)

// Component describes the most recently observed callback for one name.
// Use unique, stable component names without sensitive information.
type Component struct {
	Name     string        `json:"name"`
	Phase    app.Phase     `json:"phase"`
	Duration time.Duration `json:"duration_ns"`
	Failed   bool          `json:"failed"`
}

// Report is an independent JSON-ready snapshot. Health is optional and
// supplied by the caller; no checks run while the observer lock is held.
type Report struct {
	SchemaVersion int            `json:"schema_version"`
	Version       string         `json:"version"`
	Components    []Component    `json:"components"`
	Health        *health.Report `json:"health,omitempty"`
}

// Recorder retains one callback summary per name. Its zero value is ready
// for concurrent use. Use one recorder per application lifetime.
type Recorder struct {
	mu     sync.Mutex
	latest map[string]Component
}

// Observe implements the callback accepted by app.WithObserver. It stores
// no error objects or messages and performs no I/O.
func (r *Recorder) Observe(e app.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.latest == nil {
		r.latest = make(map[string]Component)
	}
	r.latest[e.Component] = Component{Name: e.Component, Phase: e.Phase, Duration: e.Duration, Failed: e.Err != nil}
}

// Snapshot copies summaries in name order and optionally includes a copy
// of the given dependency report with errors removed. Treat version and
// component and dependency names as visible to the report's recipients.
func (r *Recorder) Snapshot(version string, checks *health.Report) Report {
	r.mu.Lock()
	list := make([]Component, 0, len(r.latest))
	for _, c := range r.latest {
		list = append(list, c)
	}
	r.mu.Unlock()
	slices.SortFunc(list, func(a, b Component) int { return cmp.Compare(a.Name, b.Name) })
	out := Report{SchemaVersion: 1, Version: version, Components: list}
	if checks != nil {
		h := *checks
		h.Checks = slices.Clone(checks.Checks)
		for i := range h.Checks {
			h.Checks[i].Err = nil
		}
		out.Health = &h
	}
	return out
}
