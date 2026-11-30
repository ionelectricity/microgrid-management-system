// Package evcc is the adapter for an evcc instance (evcc.io), the open
// source energy manager that drives wallboxes, heat pumps, home batteries
// and PV. dc-ems reads evcc's whole state over its REST API (GET
// /api/state) and publishes the site's grid, PV, home and battery power
// and every loadpoint; operators can change a loadpoint's charge mode and
// the home battery mode through evcc.
//
// evcc gives "no compatibility promise" on its state; the adapter reads
// the documented fields of the current release (grid.power, battery.soc,
// battery.power, homePower, pvPower, loadpoints[]) and falls back to the
// older top-level fields (gridPower, batterySoc, batteryPower). Powers are
// published in kW with the dc-ems signs: grid positive while importing,
// battery positive while charging (evcc's battery power is positive while
// discharging).
package evcc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/planner"
)

// Actions.
const (
	ActionLoadpointMode = "evcc.loadpoint_mode"
	ActionBatteryMode   = "evcc.battery_mode"
	ActionMaxCurrent    = "evcc.max_current"
)

// Device is the adapter.
type Device struct {
	id       string
	cfg      *config.EVCCDevice
	base     string
	token    string
	http     *http.Client
	now      func() time.Time
	lps      []loadpoint
	describe func([]model.PointMeta)
}

// New returns the adapter for a device.
func New(d *config.Device, root *config.Config) (*Device, error) {
	if d.EVCC == nil {
		return nil, errors.New("evcc device without settings")
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: d.EVCC.InsecureSkipVerify} //nolint:gosec // bench option
	if d.EVCC.CAFile != "" {
		pem, err := os.ReadFile(root.Resolve(d.EVCC.CAFile))
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("evcc ca_file holds no PEM certificate")
		}
		tc.RootCAs = pool
	}
	return &Device{id: d.ID, cfg: d.EVCC, base: strings.TrimRight(d.EVCC.URL, "/") + "/api", token: root.Secret(d.EVCC.TokenSecret),
		now: time.Now, http: &http.Client{Timeout: d.Timeout.D(), Transport: &http.Transport{TLSClientConfig: tc, Proxy: nil,
			MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second}}}, nil
}

func (d *Device) key(q string) model.PointKey { return model.Key(d.id, q) }

// OnDiscover implements adapter.Discoverer: the loadpoints are known once
// the state has been read.
func (d *Device) OnDiscover(fn func([]model.PointMeta)) { d.describe = fn }

func num(k model.PointKey, name, unit string) model.PointMeta {
	return model.PointMeta{Key: k, Name: name, Unit: unit, Kind: model.KindNumber, Historize: true}
}

// Points implements adapter.Adapter.
func (d *Device) Points() []model.PointMeta {
	out := []model.PointMeta{
		num(d.key("grid.power"), "Grid power (import positive)", "kW"),
		num(d.key("grid.import_energy"), "Grid energy imported", "kWh"),
		num(d.key("grid.export_energy"), "Grid energy exported", "kWh"),
		num(d.key("pv.power"), "PV power", "kW"),
		num(d.key("pv.energy"), "PV energy", "kWh"),
		num(d.key("home.power"), "Home consumption", "kW"),
		num(d.key("battery.soc"), "Home battery state of charge", "%"),
		num(d.key("battery.power"), "Home battery power (charging positive)", "kW"),
		num(d.key("battery.capacity"), "Home battery capacity", "kWh"),
		{Key: d.key("battery.mode"), Name: "Home battery mode", Kind: model.KindString},
	}
	for _, lp := range d.lps {
		p := func(q string) model.PointKey { return d.key(fmt.Sprintf("lp%d.%s", lp.n, q)) }
		out = append(out,
			num(p("charge_power"), lp.title+" charging power", "kW"),
			num(p("min_current"), lp.title+" minimum current", "A"),
			num(p("max_current"), lp.title+" maximum current", "A"),
			num(p("phases"), lp.title+" active phases", ""),
			num(p("current_l1"), lp.title+" current L1", "A"),
			num(p("current_l2"), lp.title+" current L2", "A"),
			num(p("current_l3"), lp.title+" current L3", "A"),
			num(p("charged_energy"), lp.title+" energy this session", "kWh"),
			num(p("vehicle_soc"), lp.title+" vehicle state of charge", "%"),
			model.PointMeta{Key: p("charging"), Name: lp.title + " charging", Kind: model.KindBool, Historize: true},
			model.PointMeta{Key: p("connected"), Name: lp.title + " vehicle connected", Kind: model.KindBool, Historize: true},
			model.PointMeta{Key: p("mode"), Name: lp.title + " charge mode", Kind: model.KindString},
			model.PointMeta{Key: p("vehicle"), Name: lp.title + " vehicle", Kind: model.KindString},
		)
	}
	return out
}

// Actions implements adapter.Adapter.
func (d *Device) Actions() []adapter.Action {
	out := []adapter.Action{{Name: ActionLoadpointMode, MinRole: "operator",
		Description: "Set a loadpoint's charge mode (channel = loadpoint number): " + strings.Join(d.cfg.Modes, ", ") + "."},
		{Name: ActionMaxCurrent, MinRole: "operator",
			Description: "Set a loadpoint's maximum current, in A (channel = loadpoint number); evcc refuses less than its minimum current."}}
	if len(d.cfg.BatteryModes) > 0 {
		out = append(out, adapter.Action{Name: ActionBatteryMode, MinRole: "maintenance",
			Description: "Set the home battery mode: " + strings.Join(d.cfg.BatteryModes, ", ") + ", or auto to hand it back to evcc."})
	}
	return out
}

type meter struct {
	Power        *float64 `json:"power"`
	Energy       *float64 `json:"energy"`
	ReturnEnergy *float64 `json:"returnEnergy"`
	Soc          *float64 `json:"soc"`
	Capacity     *float64 `json:"capacity"`
}

type loadpoint struct {
	n             int
	Title         string   `json:"title"`
	ChargePower   *float64 `json:"chargePower"`
	ChargedEnergy *float64 `json:"chargedEnergy"`
	Charging      *bool    `json:"charging"`
	Connected     *bool    `json:"connected"`
	Mode          string   `json:"mode"`
	VehicleSoc    *float64 `json:"vehicleSoc"`
	VehicleTitle  string   `json:"vehicleTitle"`
	MinCurrent    *float64 `json:"minCurrent"`
	MaxCurrent    *float64 `json:"maxCurrent"`
	PhasesActive  *float64 `json:"phasesActive"`
	// ChargeCurrents are the phase currents, in releases that publish
	// them.
	ChargeCurrents []float64 `json:"chargeCurrents"`
	title          string
}

// state holds the fields read, from the current and older releases.
type state struct {
	Grid         json.RawMessage `json:"grid"`
	GridPower    *float64        `json:"gridPower"`
	PvPower      *float64        `json:"pvPower"`
	PvEnergy     *float64        `json:"pvEnergy"`
	HomePower    *float64        `json:"homePower"`
	Battery      json.RawMessage `json:"battery"`
	BatterySoc   *float64        `json:"batterySoc"`
	BatteryPower *float64        `json:"batteryPower"`
	BatteryMode  string          `json:"batteryMode"`
	Loadpoints   []loadpoint     `json:"loadpoints"`
}

func (d *Device) request(ctx context.Context, method, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, d.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dc-ems")
	if d.token != "" {
		req.Header.Set("Authorization", "Bearer "+d.token)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &adapter.RejectedError{Reason: "evcc refused the credentials; set evcc.token_secret to an API key"}
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return &adapter.RejectedError{Reason: fmt.Sprintf("evcc answered %s: %s", resp.Status, strings.TrimSpace(string(body)))}
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("evcc answered %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	// The state is wrapped in {"result": ...} by some releases.
	var wrapped struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Result) > 0 && wrapped.Result[0] == '{' {
		body = wrapped.Result
	}
	return json.Unmarshal(body, out)
}

// Tariff reads one of evcc's tariffs (grid, feedin, co2, planner or
// solar): the prices evcc knows, from now on, sorted by start.
func (d *Device) Tariff(ctx context.Context, name string) (planner.Rates, error) {
	var res struct {
		Rates []struct {
			Start time.Time `json:"start"`
			End   time.Time `json:"end"`
			Value *float64  `json:"value"`
			Price *float64  `json:"price"` // releases before 0.130
		} `json:"rates"`
	}
	if err := d.request(ctx, http.MethodGet, "/tariff/"+url.PathEscape(name), &res); err != nil {
		return nil, err
	}
	out := make(planner.Rates, 0, len(res.Rates))
	for _, r := range res.Rates {
		v := r.Value
		if v == nil {
			v = r.Price
		}
		if v == nil || !r.End.After(r.Start) || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		out = append(out, planner.Rate{Start: r.Start, End: r.End, Value: *v})
	}
	slices.SortFunc(out, func(a, b planner.Rate) int { return a.Start.Compare(b.Start) })
	return out, nil
}

func (d *Device) read(ctx context.Context) (*state, error) {
	var s state
	if err := d.request(ctx, http.MethodGet, "/state", &s); err != nil {
		return nil, err
	}
	for i := range s.Loadpoints {
		lp := &s.Loadpoints[i]
		lp.n = i + 1
		lp.title = lp.Title
		if lp.title == "" {
			lp.title = fmt.Sprintf("Loadpoint %d", lp.n)
		}
	}
	return &s, nil
}

// Connect implements adapter.Adapter.
func (d *Device) Connect(ctx context.Context) error {
	s, err := d.read(ctx)
	if err != nil {
		return err
	}
	changed := len(s.Loadpoints) != len(d.lps)
	for i := range s.Loadpoints {
		if !changed && d.lps[i].title != s.Loadpoints[i].title {
			changed = true
		}
	}
	if changed {
		d.lps = s.Loadpoints
		if d.describe != nil {
			d.describe(d.Points())
		}
	}
	return nil
}

func kw(w *float64, sign float64) (model.Value, bool) {
	if w == nil {
		return model.Value{}, false
	}
	return model.Number(math.Round(sign**w) / 1000), true
}

// Poll implements adapter.Adapter.
func (d *Device) Poll(ctx context.Context) ([]model.Sample, error) {
	s, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	at := d.now()
	var out []model.Sample
	put := func(q string, v model.Value, ok bool) {
		if ok {
			out = append(out, model.Sample{Key: d.key(q), Value: v, Time: at, Quality: model.QualityGood})
		}
	}
	var grid, bat meter
	_ = json.Unmarshal(s.Grid, &grid)
	_ = json.Unmarshal(s.Battery, &bat)
	if grid.Power == nil {
		grid.Power = s.GridPower
	}
	if bat.Soc == nil {
		bat.Soc = s.BatterySoc
	}
	if bat.Power == nil {
		bat.Power = s.BatteryPower
	}
	v, ok := kw(grid.Power, 1)
	put("grid.power", v, ok)
	if grid.Energy != nil {
		put("grid.import_energy", model.Number(*grid.Energy), true)
	}
	if grid.ReturnEnergy != nil {
		put("grid.export_energy", model.Number(*grid.ReturnEnergy), true)
	}
	v, ok = kw(s.PvPower, 1)
	put("pv.power", v, ok)
	if s.PvEnergy != nil {
		put("pv.energy", model.Number(*s.PvEnergy), true)
	}
	v, ok = kw(s.HomePower, 1)
	put("home.power", v, ok)
	if bat.Soc != nil {
		put("battery.soc", model.Number(*bat.Soc), true)
	}
	v, ok = kw(bat.Power, -1)
	put("battery.power", v, ok)
	if bat.Capacity != nil {
		put("battery.capacity", model.Number(*bat.Capacity), true)
	}
	if s.BatteryMode != "" {
		put("battery.mode", model.String(s.BatteryMode), true)
	}
	if len(s.Loadpoints) != len(d.lps) {
		// Loadpoints were added or removed: describe them anew.
		d.lps = s.Loadpoints
		if d.describe != nil {
			d.describe(d.Points())
		}
	}
	for _, lp := range s.Loadpoints {
		q := func(name string) string { return fmt.Sprintf("lp%d.%s", lp.n, name) }
		v, ok := kw(lp.ChargePower, 1)
		put(q("charge_power"), v, ok)
		if lp.ChargedEnergy != nil {
			put(q("charged_energy"), model.Number(math.Round(*lp.ChargedEnergy)/1000), true)
		}
		if lp.VehicleSoc != nil {
			put(q("vehicle_soc"), model.Number(*lp.VehicleSoc), true)
		}
		if lp.Charging != nil {
			put(q("charging"), model.Bool(*lp.Charging), true)
		}
		if lp.Connected != nil {
			put(q("connected"), model.Bool(*lp.Connected), true)
		}
		put(q("mode"), model.String(lp.Mode), lp.Mode != "")
		put(q("vehicle"), model.String(lp.VehicleTitle), true)
		if lp.MinCurrent != nil {
			put(q("min_current"), model.Number(*lp.MinCurrent), true)
		}
		if lp.MaxCurrent != nil {
			put(q("max_current"), model.Number(*lp.MaxCurrent), true)
		}
		if lp.PhasesActive != nil {
			put(q("phases"), model.Number(*lp.PhasesActive), true)
		}
		for i, c := range lp.ChargeCurrents {
			if i < 3 && !math.IsNaN(c) {
				put(fmt.Sprintf("lp%d.current_l%d", lp.n, i+1), model.Number(math.Round(c*100)/100), true)
			}
		}
	}
	return out, nil
}

// Execute implements adapter.Adapter.
func (d *Device) Execute(ctx context.Context, c adapter.Command) (adapter.Result, error) {
	switch c.Action {
	case ActionLoadpointMode:
		mode := c.Value.Text()
		if c.Value.Kind() != model.KindString || !slices.Contains(d.cfg.Modes, mode) {
			return adapter.Result{}, &adapter.InvalidError{Reason: "the mode must be one of " + strings.Join(d.cfg.Modes, ", ")}
		}
		if c.Channel < 1 || c.Channel > len(d.lps) {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("evcc has loadpoints 1-%d (the channel field)", len(d.lps))}
		}
		if err := d.request(ctx, http.MethodPost, fmt.Sprintf("/loadpoints/%d/mode/%s", c.Channel, url.PathEscape(mode)), nil); err != nil {
			return adapter.Result{}, err
		}
		want := []model.Value{model.String(mode)}
		if mode == "pv" || mode == "minpv" {
			// evcc maps the deprecated modes to smart.
			want = append(want, model.String("smart"))
		}
		return adapter.Result{Message: fmt.Sprintf("evcc set loadpoint %d to %s", c.Channel, mode),
			Expect: []adapter.Expectation{{Key: d.key(fmt.Sprintf("lp%d.mode", c.Channel)), AnyOf: want}}}, nil
	case ActionMaxCurrent:
		a, ok := c.Value.Float()
		if !ok || a <= 0 || a > 500 || math.IsNaN(a) {
			return adapter.Result{}, &adapter.InvalidError{Reason: "the maximum current is a number of amperes"}
		}
		if c.Channel < 1 || c.Channel > len(d.lps) {
			return adapter.Result{}, &adapter.InvalidError{Reason: fmt.Sprintf("evcc has loadpoints 1-%d (the channel field)", len(d.lps))}
		}
		v := strconv.FormatFloat(math.Round(a*10)/10, 'f', -1, 64)
		if err := d.request(ctx, http.MethodPost, fmt.Sprintf("/loadpoints/%d/maxcurrent/%s", c.Channel, v), nil); err != nil {
			return adapter.Result{}, err
		}
		want, _ := strconv.ParseFloat(v, 64)
		return adapter.Result{Message: fmt.Sprintf("evcc set loadpoint %d's maximum current to %s A", c.Channel, v),
			Expect: []adapter.Expectation{{Key: d.key(fmt.Sprintf("lp%d.max_current", c.Channel)), AnyOf: []model.Value{model.Number(want)}}}}, nil
	case ActionBatteryMode:
		mode := c.Value.Text()
		if mode == "auto" {
			if err := d.request(ctx, http.MethodDelete, "/batterymode", nil); err != nil {
				return adapter.Result{}, err
			}
			return adapter.Result{Message: "evcc controls the home battery again"}, nil
		}
		if c.Value.Kind() != model.KindString || !slices.Contains(d.cfg.BatteryModes, mode) {
			return adapter.Result{}, &adapter.InvalidError{Reason: "the battery mode must be auto or one of " + strings.Join(d.cfg.BatteryModes, ", ")}
		}
		if err := d.request(ctx, http.MethodPost, "/batterymode/"+url.PathEscape(mode), nil); err != nil {
			return adapter.Result{}, err
		}
		return adapter.Result{Message: "evcc set the home battery mode to " + mode,
			Expect: []adapter.Expectation{{Key: d.key("battery.mode"), AnyOf: []model.Value{model.String(mode)}}}}, nil
	}
	return adapter.Result{}, adapter.ErrUnsupported
}

// Close implements adapter.Adapter.
func (d *Device) Close() error {
	d.http.CloseIdleConnections()
	return nil
}
