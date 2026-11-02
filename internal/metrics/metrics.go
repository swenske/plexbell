// Package metrics keeps a few counters and gauges and writes them in the Prometheus text format.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

type family struct {
	help, typ string
	values    map[string]float64 // rendered label set -> value
}

// Registry holds metric families.
type Registry struct {
	mu       sync.Mutex
	families map[string]*family
}

// New returns an empty registry.
func New() *Registry { return &Registry{families: map[string]*family{}} }

// Default is the process-wide registry.
var Default = New()

func (r *Registry) fam(name, typ, help string) *family {
	f := r.families[name]
	if f == nil {
		f = &family{help: help, typ: typ, values: map[string]float64{}}
		r.families[name] = f
	}
	return f
}

func labels(kv []string) string {
	if len(kv) == 0 {
		return ""
	}
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		v := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(kv[i+1])
		parts = append(parts, fmt.Sprintf(`%s="%s"`, kv[i], v))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// Add increments a counter (labels as name, value pairs).
func (r *Registry) Add(name, help string, delta float64, kv ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fam(name, "counter", help).values[labels(kv)] += delta
}

// Set sets a gauge.
func (r *Registry) Set(name, help string, v float64, kv ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fam(name, "gauge", help).values[labels(kv)] = v
}

// Get returns a value (tests).
func (r *Registry) Get(name string, kv ...string) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.families[name]; f != nil {
		return f.values[labels(kv)]
	}
	return 0
}

// Write renders every family in the text exposition format, sorted.
func (r *Registry) Write(w io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.families))
	for n := range r.families {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		f := r.families[n]
		if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", n, f.help, n, f.typ); err != nil {
			return err
		}
		keys := make([]string, 0, len(f.values))
		for k := range f.values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, err := fmt.Fprintf(w, "%s%s %g\n", n, k, f.values[k]); err != nil {
				return err
			}
		}
	}
	return nil
}
