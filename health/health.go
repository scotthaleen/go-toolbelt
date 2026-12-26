// Package health checks application dependencies on demand. It does not
// control startup, restart components, or define process liveness.
package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Status is the aggregate state of a registry or an individual dependency.
type Status string

const (
	Healthy   Status = "healthy"
	Degraded  Status = "degraded"
	Unhealthy Status = "unhealthy"
)

// Check describes a dependency. Run must honor cancellation and be safe
// for concurrent invocation. A zero Timeout defaults to one second.
type Check struct {
	Name     string
	Run      func(context.Context) error
	Timeout  time.Duration
	Optional bool
}

// Result describes one probe. Err is for trusted callers only.
type Result struct {
	Name     string        `json:"name"`
	Status   Status        `json:"status"`
	Optional bool          `json:"optional"`
	Duration time.Duration `json:"duration_ns"`
	Err      error         `json:"-"`
}

// Report lists results in configuration order.
type Report struct {
	Status Status   `json:"status"`
	Checks []Result `json:"checks"`
}

// Ready reports whether every required check succeeded.
func (r Report) Ready() bool { return r.Status == Healthy || r.Status == Degraded }

// Registry shares its concurrency limit across all callers.
type Registry struct {
	checks []Check
	slots  chan struct{}
}

// New validates and copies the checks. At least one check is required.
func New(limit int, checks ...Check) (*Registry, error) {
	if limit < 1 || len(checks) == 0 {
		return nil, errors.New("health: positive concurrency and at least one check required")
	}
	list := append([]Check(nil), checks...)
	seen := map[string]bool{}
	for i, c := range list {
		if strings.TrimSpace(c.Name) == "" || seen[c.Name] || c.Run == nil || c.Timeout < 0 {
			return nil, errors.New("health: invalid or duplicate check")
		}
		seen[c.Name] = true
		if c.Timeout == 0 {
			list[i].Timeout = time.Second
		}
	}
	return &Registry{checks: list, slots: make(chan struct{}, min(limit, len(list)))}, nil
}

// Check waits for started probes to return. Each timeout starts when its
// probe gets a slot; pass a parent deadline to bound the whole report.
func (r *Registry) Check(ctx context.Context) Report {
	report := Report{Status: Healthy, Checks: make([]Result, len(r.checks))}
	var wg sync.WaitGroup
	for i, c := range r.checks {
		result := &report.Checks[i]
		*result = Result{Name: c.Name, Optional: c.Optional, Status: Unhealthy}
		select {
		case <-ctx.Done():
			result.Err = ctx.Err()
		case r.slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-r.slots }()
				start := time.Now()
				probe, cancel := context.WithTimeout(ctx, c.Timeout)
				defer cancel()
				if result.Err = probe.Err(); result.Err == nil {
					result.Err = c.Run(probe)
					if result.Err == nil {
						result.Err = probe.Err()
					}
				}
				result.Duration = time.Since(start)
				if result.Err == nil {
					result.Status = Healthy
				}
			})
		}
	}
	wg.Wait()
	for _, v := range report.Checks {
		if v.Status == Healthy {
			continue
		}
		if !v.Optional {
			report.Status = Unhealthy
			break
		}
		report.Status = Degraded
	}
	if ctx.Err() != nil {
		report.Status = Unhealthy
	}
	return report
}

// Handler exposes only aggregate status. It returns 503 on required
// dependency failure or overall timeout. The app owns routing and access.
func (r *Registry) Handler(timeout time.Duration) http.Handler {
	if timeout <= 0 {
		panic("health: positive handler timeout required")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), timeout)
		defer cancel()
		report := r.Check(ctx)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !report.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(struct {
			Status Status `json:"status"`
		}{report.Status})
	})
}
