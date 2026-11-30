package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/journal"
)

// energyParams are the parameters of an energy query, from a URL or RPC.
type energyParams struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Step   string   `json:"step"`
	Meters []string `json:"meters"`
}

func energyParamsOf(q url.Values) energyParams {
	return energyParams{From: q.Get("from"), To: q.Get("to"), Step: q.Get("step"), Meters: splitList(q.Get("meters"))}
}

// energyQuery runs a query. The range defaults to today in the site's
// time, the step to 15 minutes.
func (srv *Server) energyQuery(ctx context.Context, p energyParams) (*energy.Result, error) {
	if srv.s.Energy == nil {
		return nil, errNotFound("energy accounting is not running")
	}
	loc := srv.s.Config.Location()
	now := time.Now()
	q := energy.Query{Step: p.Step, Meters: p.Meters, Loc: loc}
	if q.Step == "" {
		q.Step = "15m"
	}
	var err error
	if q.To, err = parseTime(p.To, now); err != nil {
		return nil, invalid("to: %v", err)
	}
	if q.From, err = parseTime(p.From, energy.Align(now, "1d", loc)); err != nil {
		return nil, invalid("from: %v", err)
	}
	res, err := srv.s.Energy.Query(ctx, q)
	if err == nil && srv.s.Tariffs != nil {
		res.Currency = srv.s.Tariffs.Currency()
	}
	return res, err
}

// tariffsInfo returns the tariffs over a range, by default the next 24
// hours.
func (srv *Server) tariffsInfo(from, to string) (map[string]any, error) {
	out := map[string]any{"tariffs": []any{}}
	if srv.s.Tariffs == nil {
		return out, nil
	}
	now := time.Now()
	t, err := parseTime(to, now.Add(24*time.Hour))
	if err != nil {
		return nil, invalid("to: %v", err)
	}
	f, err := parseTime(from, now)
	if err != nil {
		return nil, invalid("from: %v", err)
	}
	if !t.After(f) || t.Sub(f) > 8*24*time.Hour {
		return nil, invalid("the range must be positive and at most 8 days")
	}
	out["currency"] = srv.s.Tariffs.Currency()
	out["tariffs"] = srv.s.Tariffs.Status(f, t)
	return out, nil
}

func (srv *Server) tariffs(w http.ResponseWriter, r *http.Request) error {
	out, err := srv.tariffsInfo(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (srv *Server) plans(w http.ResponseWriter, _ *http.Request) error {
	if srv.s.Plans == nil {
		return writeJSON(w, http.StatusOK, []any{})
	}
	return writeJSON(w, http.StatusOK, srv.s.Plans.List())
}

func (srv *Server) energyGet(w http.ResponseWriter, r *http.Request) error {
	res, err := srv.energyQuery(r.Context(), energyParamsOf(r.URL.Query()))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, res)
}

func (srv *Server) energyCSV(w http.ResponseWriter, r *http.Request) error {
	res, err := srv.energyQuery(r.Context(), energyParamsOf(r.URL.Query()))
	if err != nil {
		return err
	}
	loc := srv.s.Config.Location()
	name := fmt.Sprintf("%s-energy-%s-%s.csv", srv.s.Config.Site.ID, res.Step, res.From.In(loc).Format("20060102T1504"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	return energy.WriteCSV(w, res, loc)
}

func (srv *Server) energyMeters(w http.ResponseWriter, _ *http.Request) error {
	if srv.s.Energy == nil {
		return writeJSON(w, http.StatusOK, []energy.Meter{})
	}
	return writeJSON(w, http.StatusOK, srv.s.Energy.Meters())
}

func (srv *Server) circuits(w http.ResponseWriter, _ *http.Request) error {
	if srv.s.Circuits == nil {
		return writeJSON(w, http.StatusOK, []any{})
	}
	return writeJSON(w, http.StatusOK, srv.s.Circuits.List())
}

// circuitLimits lowers a circuit's limits, or restores its ratings with
// zero. The change is in the audit trail.
func (srv *Server) circuitLimits(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		MaxPower   float64 `json:"maxPower"`
		MaxCurrent float64 `json:"maxCurrent"`
		Reason     string  `json:"reason"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	id := r.PathValue("id")
	found := false
	for _, c := range srv.s.Circuits.List() {
		found = found || c.ID == id
	}
	if !found {
		return errNotFound("no circuit " + id)
	}
	st, err := srv.s.Circuits.SetLimits(r.Context(), id, body.MaxPower, body.MaxCurrent)
	if err != nil {
		return err
	}
	user := sessionOf(r).User.Username
	srv.s.Journal.Post(journal.Event{Kind: journal.KindCommand, Severity: journal.Info, Source: "circuit/" + id, Actor: user,
		Message: fmt.Sprintf("%s limits set to %g kW and %g A (zero is the rating)", st.Name, body.MaxPower, body.MaxCurrent),
		Data:    map[string]any{"maxPower": body.MaxPower, "maxCurrent": body.MaxCurrent, "reason": body.Reason}})
	return writeJSON(w, http.StatusOK, st)
}
