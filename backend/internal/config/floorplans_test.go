package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFloorPlans(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.svg"), []byte(`<?xml version="1.0"?><svg viewBox="0 0 10 10"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fake.svg"), []byte("<html><script>alert(1)</script></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(minimal+`floorplans:
  - { id: a, image: a.svg, width: 10, height: 10, markers: [{ x: 5, y: 5, points: [sim/battery.soc] }] }
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := c.FloorPlans[0]; f.ImageType != "image/svg+xml" || len(f.ImageData) == 0 || f.Name != "a" {
		t.Fatalf("plan %+v", f)
	}
	errs := func(raw string) string {
		_, err := Parse([]byte(minimal+raw), dir)
		if err == nil {
			return ""
		}
		return err.Error()
	}
	all := errs(`floorplans:
  - { id: b, image: a.svg, width: 10, height: 10, markers: [{ x: 5, y: 5, device: nope }, { x: 11, y: 5, points: [x/y] }, { x: 1, y: 1 }] }
  - { id: c, image: c.gif, width: 0, height: 10 }
`)
	for _, want := range []string{`"nope" is not a device`, "x and y must lie within", "needs points and/or a device", "must be an .svg",
		"width and height must be positive"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	// The images are read once the configuration is valid.
	all = errs(`floorplans:
  - { id: b, image: fake.svg, width: 10, height: 10, markers: [{ x: 5, y: 5, points: [x/y] }] }
  - { id: d, image: missing.png, width: 10, height: 10, markers: [{ x: 5, y: 5, points: [x/y] }] }
`)
	for _, want := range []string{"is not an SVG file", "missing.png"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
}
