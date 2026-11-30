package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

// FloorPlan is a plan for the API.
type FloorPlan struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Width   float64           `json:"width"`
	Height  float64           `json:"height"`
	Image   string            `json:"image"`
	Markers []FloorPlanMarker `json:"markers"`
	cfg     *config.FloorPlan `json:"-"`
}

// FloorPlanMarker is one marker.
type FloorPlanMarker struct {
	X      float64  `json:"x"`
	Y      float64  `json:"y"`
	Label  string   `json:"label,omitempty"`
	Points []string `json:"points"`
	Device string   `json:"device,omitempty"`
}

func (srv *Server) floorPlans() []FloorPlan {
	out := make([]FloorPlan, 0, len(srv.s.Config.FloorPlans))
	for i := range srv.s.Config.FloorPlans {
		f := &srv.s.Config.FloorPlans[i]
		fp := FloorPlan{ID: f.ID, Name: f.Name, Width: f.Width, Height: f.Height, Image: "/api/v1/floorplans/" + f.ID + "/image",
			Markers: make([]FloorPlanMarker, 0, len(f.Markers)), cfg: f}
		for _, m := range f.Markers {
			pts := m.Points
			if pts == nil {
				pts = []string{}
			}
			fp.Markers = append(fp.Markers, FloorPlanMarker{X: m.X, Y: m.Y, Label: m.Label, Points: pts, Device: m.Device})
		}
		out = append(out, fp)
	}
	return out
}

func (srv *Server) listFloorPlans(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, srv.floorPlans())
}

// floorPlanImage serves a plan's image, read at start. An SVG may not run
// scripts or load anything, even when opened on its own.
func (srv *Server) floorPlanImage(w http.ResponseWriter, r *http.Request) error {
	for _, fp := range srv.floorPlans() {
		if fp.ID != r.PathValue("id") || fp.cfg.ImageData == nil {
			continue
		}
		sum := sha256.Sum256(fp.cfg.ImageData)
		h := w.Header()
		h.Set("Content-Type", fp.cfg.ImageType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
		h.Set("Cache-Control", "private, max-age=300")
		h.Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(fp.cfg.ImageData))
		return nil
	}
	return errNotFound("no floor plan " + r.PathValue("id"))
}
