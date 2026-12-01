package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// FloorPlan is a drawing of a room or a site with markers on it: live
// values and the state of devices and alarms where they are.
type FloorPlan struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Image is an SVG, PNG, JPEG or WebP file, relative to this file. It
	// is read once at start, at most 10 MiB.
	Image string `yaml:"image"`
	// Width and Height are the image's coordinate space, in which the
	// markers are placed: the SVG viewBox, or the pixels of a picture.
	Width   float64       `yaml:"width"`
	Height  float64       `yaml:"height"`
	Markers []FloorMarker `yaml:"markers"`

	// ImageData and ImageType are the image as read.
	ImageData []byte `yaml:"-"`
	ImageType string `yaml:"-"`
}

// FloorMarker is one marker on a plan.
type FloorMarker struct {
	X     float64 `yaml:"x"`
	Y     float64 `yaml:"y"`
	Label string  `yaml:"label"`
	// Points are shown on the marker, the first in it and every one in
	// its tooltip; their alarms colour it.
	Points []string `yaml:"points"`
	// Device colours the marker by its communication and its alarms, and
	// opens its page.
	Device string `yaml:"device"`
}

// MaxFloorPlanImage is the largest image a plan may have.
const MaxFloorPlanImage = 10 << 20

var imageTypes = map[string]string{".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp"}

func validateFloorPlans(v *validator, c *Config) {
	ids := map[string]bool{}
	for i := range c.FloorPlans {
		f := &c.FloorPlans[i]
		p := fmt.Sprintf("floorplans[%d]", i)
		if !model.ValidID(f.ID) {
			v.add(p+".id", "must be 1-64 characters from a-z, 0-9, '-' and '_'")
		} else if ids[f.ID] {
			v.add(p+".id", "%q is used twice", f.ID)
		}
		ids[f.ID] = true
		if f.Name == "" {
			f.Name = f.ID
		}
		if _, ok := imageTypes[strings.ToLower(filepath.Ext(f.Image))]; !ok {
			v.add(p+".image", "must be an .svg, .png, .jpg or .webp file")
		}
		if f.Width <= 0 || f.Height <= 0 || f.Width > 100000 || f.Height > 100000 {
			v.add(p, "width and height must be positive: the image's coordinate space")
		}
		for j, m := range f.Markers {
			mp := fmt.Sprintf("%s.markers[%d]", p, j)
			if m.X < 0 || m.Y < 0 || m.X > f.Width || m.Y > f.Height {
				v.add(mp, "x and y must lie within width and height")
			}
			if len(m.Points) == 0 && m.Device == "" {
				v.add(mp, "needs points and/or a device")
			}
			for _, k := range m.Points {
				if _, err := model.ParseKey(k); err != nil {
					v.add(mp+".points", "%v", err)
				}
			}
			if m.Device != "" && c.Device(m.Device) == nil && !ReservedIDs[m.Device] {
				v.add(mp+".device", "%q is not a device", m.Device)
			}
		}
	}
}

// loadFloorPlans reads the plans' images.
func (c *Config) loadFloorPlans(v *validator) {
	for i := range c.FloorPlans {
		f := &c.FloorPlans[i]
		if f.Image == "" {
			continue
		}
		p := fmt.Sprintf("floorplans[%d].image", i)
		path := c.Resolve(f.Image)
		st, err := os.Stat(path)
		if err != nil {
			v.add(p, "%v", err)
			continue
		}
		if st.Size() > MaxFloorPlanImage {
			v.add(p, "is larger than 10 MiB")
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			v.add(p, "%v", err)
			continue
		}
		t := imageTypes[strings.ToLower(filepath.Ext(path))]
		if t == "image/svg+xml" && !bytes.Contains(b[:min(len(b), 4096)], []byte("<svg")) {
			v.add(p, "is not an SVG file")
			continue
		}
		f.ImageData, f.ImageType = b, t
	}
}
