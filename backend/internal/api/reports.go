package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/report"
)

func (srv *Server) reports(w http.ResponseWriter, r *http.Request) error {
	files, err := srv.s.Reports.Archive()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"schedules": srv.s.Reports.Schedules(r.Context()), "archive": files})
}

// sitePDF makes the report for a period, by default the last seven days
// from midnight.
func (srv *Server) sitePDF(w http.ResponseWriter, r *http.Request) error {
	loc := srv.s.Config.Location()
	now := time.Now()
	q := r.URL.Query()
	to, err := parseTime(q.Get("to"), now)
	if err != nil {
		return invalid("to: %v", err)
	}
	from, err := parseTime(q.Get("from"), energy.Align(now, "1d", loc).AddDate(0, 0, -7))
	if err != nil {
		return invalid("from: %v", err)
	}
	var buf bytes.Buffer
	if err := srv.s.Reports.Generate(r.Context(), &buf, from, to); err != nil {
		if errors.Is(err, report.ErrRange) {
			return invalid("%v", err)
		}
		return err
	}
	name := fmt.Sprintf("%s-report-%s-%s.pdf", srv.s.Config.Site.ID, from.In(loc).Format("20060102T1504"), to.In(loc).Format("20060102T1504"))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write(buf.Bytes())
	return err
}

func (srv *Server) archivedReport(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	f, err := srv.s.Reports.Open(name)
	if err != nil {
		return errNotFound("no report " + name + " in the archive")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", st.ModTime(), io.ReadSeeker(f))
	return nil
}

// runReport makes a schedule's latest due report now, and sends it.
func (srv *Server) runReport(w http.ResponseWriter, r *http.Request) error {
	run, err := srv.s.Reports.RunNow(r.Context(), r.PathValue("id"), sessionOf(r).User.Username)
	if errors.Is(err, report.ErrNoSchedule) {
		return errNotFound("no report schedule " + r.PathValue("id"))
	}
	if err != nil && run == nil {
		return err
	}
	return writeJSON(w, http.StatusOK, run)
}
