package metrics

import (
	"strings"
	"testing"
)

func TestExposition(t *testing.T) {
	r := New()
	r.Counter("x_total", "A counter.").Add(2)
	v := r.GaugeVec("y", "A gauge.", "device")
	v.With(`a"b`).Set(1.5)
	v.With("c").Set(-3)
	r.GaugeFunc("z", "Computed.", func() float64 { return 7 })
	var b strings.Builder
	if _, err := r.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	want := `# HELP x_total A counter.
# TYPE x_total counter
x_total 2
# HELP y A gauge.
# TYPE y gauge
y{device="a\"b"} 1.5
y{device="c"} -3
# HELP z Computed.
# TYPE z gauge
z 7
`
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}
