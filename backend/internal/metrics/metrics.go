// Package metrics is a small registry of counters and gauges written in the
// Prometheus text exposition format (version 0.0.4). It avoids the full
// client library to keep the binary small for 512 MB boards.
package metrics

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Registry holds metric families.
type Registry struct {
	mu       sync.Mutex
	families map[string]*family
}

type family struct {
	name, help, typ string
	labels          []string
	mu              sync.Mutex
	series          map[string]*Value
	fn              func() float64
}

// Value is one series. It is safe for concurrent use.
type Value struct {
	labelValues []string
	bits        atomic.Uint64
}

// Add adds d to the value.
func (v *Value) Add(d float64) {
	for {
		old := v.bits.Load()
		if v.bits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+d)) {
			return
		}
	}
}

// Inc adds one.
func (v *Value) Inc() { v.Add(1) }

// Set replaces the value.
func (v *Value) Set(f float64) { v.bits.Store(math.Float64bits(f)) }

// Get returns the value.
func (v *Value) Get() float64 { return math.Float64frombits(v.bits.Load()) }

// Vec is a family with labels.
type Vec struct{ f *family }

// With returns the series for the given label values, creating it.
func (v Vec) With(labelValues ...string) *Value {
	if len(labelValues) != len(v.f.labels) {
		panic(fmt.Sprintf("metric %s wants %d labels, got %d", v.f.name, len(v.f.labels), len(labelValues)))
	}
	k := strings.Join(labelValues, "\xff")
	v.f.mu.Lock()
	defer v.f.mu.Unlock()
	s, ok := v.f.series[k]
	if !ok {
		s = &Value{labelValues: slices.Clone(labelValues)}
		v.f.series[k] = s
	}
	return s
}

// Delete removes the series for the given label values.
func (v Vec) Delete(labelValues ...string) {
	v.f.mu.Lock()
	delete(v.f.series, strings.Join(labelValues, "\xff"))
	v.f.mu.Unlock()
}

// New returns an empty registry.
func New() *Registry { return &Registry{families: map[string]*family{}} }

func (r *Registry) add(name, help, typ string, labels []string) *family {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f, ok := r.families[name]; ok {
		return f
	}
	f := &family{name: name, help: help, typ: typ, labels: labels, series: map[string]*Value{}}
	r.families[name] = f
	return f
}

// Counter registers a counter without labels.
func (r *Registry) Counter(name, help string) *Value {
	return Vec{r.add(name, help, "counter", nil)}.With()
}

// CounterVec registers a counter with labels.
func (r *Registry) CounterVec(name, help string, labels ...string) Vec {
	return Vec{r.add(name, help, "counter", labels)}
}

// Gauge registers a gauge without labels.
func (r *Registry) Gauge(name, help string) *Value {
	return Vec{r.add(name, help, "gauge", nil)}.With()
}

// GaugeVec registers a gauge with labels.
func (r *Registry) GaugeVec(name, help string, labels ...string) Vec {
	return Vec{r.add(name, help, "gauge", labels)}
}

// GaugeFunc registers a gauge whose value fn computes at scrape time.
func (r *Registry) GaugeFunc(name, help string, fn func() float64) {
	f := r.add(name, help, "gauge", nil)
	f.fn = fn
}

// WriteTo writes every family in the text exposition format.
func (r *Registry) WriteTo(w io.Writer) (int64, error) {
	r.mu.Lock()
	fams := make([]*family, 0, len(r.families))
	for _, f := range r.families {
		fams = append(fams, f)
	}
	r.mu.Unlock()
	slices.SortFunc(fams, func(a, b *family) int { return strings.Compare(a.name, b.name) })

	cw := &countingWriter{w: bufio.NewWriter(w)}
	for _, f := range fams {
		fmt.Fprintf(cw, "# HELP %s %s\n# TYPE %s %s\n", f.name, escapeHelp(f.help), f.name, f.typ)
		if f.fn != nil {
			fmt.Fprintf(cw, "%s %s\n", f.name, formatFloat(f.fn()))
			continue
		}
		f.mu.Lock()
		series := make([]*Value, 0, len(f.series))
		for _, s := range f.series {
			series = append(series, s)
		}
		f.mu.Unlock()
		slices.SortFunc(series, func(a, b *Value) int {
			return strings.Compare(strings.Join(a.labelValues, "\xff"), strings.Join(b.labelValues, "\xff"))
		})
		for _, s := range series {
			cw.WriteString(f.name)
			if len(f.labels) > 0 {
				cw.WriteString("{")
				for i, l := range f.labels {
					if i > 0 {
						cw.WriteString(",")
					}
					fmt.Fprintf(cw, `%s="%s"`, l, escapeLabel(s.labelValues[i]))
				}
				cw.WriteString("}")
			}
			fmt.Fprintf(cw, " %s\n", formatFloat(s.Get()))
		}
	}
	err := cw.w.(*bufio.Writer).Flush()
	return cw.n, err
}

// RegisterRuntime adds Go runtime and process gauges.
func (r *Registry) RegisterRuntime() {
	r.GaugeFunc("go_goroutines", "Number of goroutines.", func() float64 { return float64(runtime.NumGoroutine()) })
	r.GaugeFunc("go_memstats_heap_alloc_bytes", "Bytes of allocated heap objects.", func() float64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc)
	})
	r.GaugeFunc("process_resident_memory_bytes", "Resident memory size in bytes.", residentMemory)
}

func residentMemory() float64 {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return math.NaN()
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return math.NaN()
	}
	pages, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return math.NaN()
	}
	return pages * float64(os.Getpagesize())
}

func formatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

var (
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	labelEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
)

func escapeHelp(s string) string  { return helpEscaper.Replace(s) }
func escapeLabel(s string) string { return labelEscaper.Replace(s) }

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (c *countingWriter) WriteString(s string) {
	_, _ = c.Write([]byte(s))
}
