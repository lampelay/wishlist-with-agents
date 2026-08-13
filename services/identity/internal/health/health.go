// Package health exposes the per-dependency health checks used by
// the readiness probe. Each check is bounded by a short timeout
// and reports ok/down with latency.
package health

import (
	"context"
	"sync"
	"time"
)

// Status is the wire status of a dependency on a health response.
type Status string

const (
	StatusOK    Status = "ok"
	StatusDown  Status = "down"
)

// Dependency is a single named check.
type Dependency struct {
	Name      string
	Status    Status
	LatencyMs int
}

// Result is the aggregate report for a probe.
type Result struct {
	Status       Status
	UptimeSec    int
	Dependencies []Dependency
}

// Check is the contract for a single dependency check.
type Check interface {
	Name() string
	Run(ctx context.Context) error
}

// Func is a function adapter for Check.
type Func struct {
	N string
	F func(context.Context) error
}

func (f Func) Name() string { return f.N }
func (f Func) Run(ctx context.Context) error { return f.F(ctx) }

// RunAll executes every check in parallel and returns the aggregate.
// Overall status is StatusDown if any single check fails.
func RunAll(ctx context.Context, checks []Check, started time.Time) Result {
	r := Result{
		UptimeSec: int(time.Since(started).Seconds()),
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	r.Status = StatusOK
	for _, ch := range checks {
		ch := ch
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			start := time.Now()
			err := ch.Run(cctx)
			d := time.Since(start)
			dep := Dependency{
				Name:      ch.Name(),
				LatencyMs: int(d.Milliseconds()),
			}
			if err != nil {
				dep.Status = StatusDown
			} else {
				dep.Status = StatusOK
			}
			mu.Lock()
			defer mu.Unlock()
			r.Dependencies = append(r.Dependencies, dep)
			if dep.Status == StatusDown {
				r.Status = StatusDown
			}
		}()
	}
	wg.Wait()
	return r
}
