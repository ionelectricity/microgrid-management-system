// Package report writes the site report, a PDF for a period: energy per
// meter with costs and a daily chart, the environment per zone, the
// devices' communication availability, the alarms raised, the
// notifications sent and the operators' commands.
//
// Everything in it comes from the database, as the API serves it: the
// 15-minute energy slots, the historian's one-minute tier, the alarm,
// notification and command logs. The PDF is drawn with go-pdf/fpdf (MIT
// License) in the Go fonts (BSD License), which cover the characters of
// the names and units, such as °C, kΩ and Portuguese text.
package report

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"

	"github.com/sampaio96/modsecur-ems/backend/internal/alarm"
	"github.com/sampaio96/modsecur-ems/backend/internal/collector"
	"github.com/sampaio96/modsecur-ems/backend/internal/command"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/energy"
	"github.com/sampaio96/modsecur-ems/backend/internal/envmon"
	"github.com/sampaio96/modsecur-ems/backend/internal/historian"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
	"github.com/sampaio96/modsecur-ems/backend/internal/notification"
)

// Sources are where the report's data come from.
type Sources struct {
	Config        *config.Config
	Energy        *energy.Service
	Currency      string
	Historian     *historian.Historian
	Alarms        *alarm.Engine
	Notifications *notification.Store
	Commands      *command.Service
	Version       string
	Now           func() time.Time
}

// Limits of the listed rows; the counts are always complete.
const (
	maxAlarmRows   = 300
	maxNotifyRows  = 100
	maxCommandRows = 200
)

// MaxRange is the longest period a report covers.
const MaxRange = 366 * 24 * time.Hour

// ErrRange is a period that cannot be reported.
var ErrRange = fmt.Errorf("the report period must be positive and at most 366 days")

type doc struct {
	pdf *fpdf.Fpdf
	loc *time.Location
	src Sources
	w   float64 // printable width
}

const (
	margin = 15.0
	font   = "go"
)

// Write writes the report for [from, to).
func Write(ctx context.Context, out io.Writer, src Sources, from, to time.Time) error {
	if !to.After(from) || to.Sub(from) > MaxRange {
		return ErrRange
	}
	if src.Now == nil {
		src.Now = time.Now
	}
	loc := src.Config.Location()
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(margin, margin, margin)
	pdf.SetAutoPageBreak(true, margin+5)
	pdf.AddUTF8FontFromBytes(font, "", goregular.TTF)
	pdf.AddUTF8FontFromBytes(font, "B", gobold.TTF)
	site := src.Config.Site.Name
	pdf.SetTitle("Site report: "+site, true)
	pdf.SetAuthor("dc-ems "+src.Version, true)
	pdf.SetCreator("dc-ems "+src.Version, true)
	pdf.SetCreationDate(src.Now())
	pdf.AliasNbPages("{nb}")
	generated := src.Now().In(loc).Format("2006-01-02 15:04 MST")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-margin)
		pdf.SetFont(font, "", 8)
		pdf.SetTextColor(100, 116, 139)
		pdf.CellFormat(0, 5, fmt.Sprintf("%s · site report · generated %s by dc-ems %s", site, generated, src.Version), "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 5, fmt.Sprintf("Page %d of {nb}", pdf.PageNo()), "", 0, "R", false, 0, "")
	})
	w, _ := pdf.GetPageSize()
	d := &doc{pdf: pdf, loc: loc, src: src, w: w - 2*margin}
	pdf.AddPage()
	d.title(from, to)
	if err := d.energy(ctx, from, to); err != nil {
		return err
	}
	if err := d.environment(ctx, from, to); err != nil {
		return err
	}
	if err := d.availability(ctx, from, to); err != nil {
		return err
	}
	if err := d.alarms(ctx, from, to); err != nil {
		return err
	}
	if err := d.notifications(ctx, from, to); err != nil {
		return err
	}
	if err := d.commands(ctx, from, to); err != nil {
		return err
	}
	if err := pdf.Error(); err != nil {
		return err
	}
	return pdf.Output(out)
}

func (d *doc) title(from, to time.Time) {
	p := d.pdf
	p.SetFont(font, "B", 20)
	p.SetTextColor(15, 23, 42)
	p.CellFormat(0, 10, "Site report", "", 1, "L", false, 0, "")
	p.SetFont(font, "", 12)
	p.CellFormat(0, 7, d.src.Config.Site.Name, "", 1, "L", false, 0, "")
	p.SetFont(font, "", 10)
	p.SetTextColor(71, 85, 105)
	p.CellFormat(0, 6, fmt.Sprintf("%s to %s (%s)", d.when(from), d.when(to), d.loc.String()), "", 1, "L", false, 0, "")
	p.Ln(3)
}

func (d *doc) when(t time.Time) string { return t.In(d.loc).Format("2006-01-02 15:04") }

func (d *doc) heading(s string) {
	p := d.pdf
	if p.GetY() > 250 {
		p.AddPage()
	}
	p.Ln(4)
	p.SetFont(font, "B", 13)
	p.SetTextColor(15, 23, 42)
	p.CellFormat(0, 8, s, "B", 1, "L", false, 0, "")
	p.Ln(2)
}

func (d *doc) note(s string) {
	p := d.pdf
	p.SetFont(font, "", 9)
	p.SetTextColor(71, 85, 105)
	p.MultiCell(0, 4.5, s, "", "L", false)
	p.Ln(1)
}

// fit shortens s to width w.
func (d *doc) fit(s string, w float64) string {
	if d.pdf.GetStringWidth(s) <= w-2 {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && d.pdf.GetStringWidth(string(r)+"…") > w-2 {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

type column struct {
	title string
	width float64 // fraction of the printable width
	align string
}

// table draws rows, repeating the header on each page.
func (d *doc) table(cols []column, rows [][]string) {
	p := d.pdf
	header := func() {
		p.SetFont(font, "B", 8.5)
		p.SetFillColor(226, 232, 240)
		p.SetTextColor(15, 23, 42)
		for _, c := range cols {
			p.CellFormat(c.width*d.w, 6, d.fit(c.title, c.width*d.w), "", 0, c.align, true, 0, "")
		}
		p.Ln(-1)
	}
	header()
	p.SetFont(font, "", 8.5)
	for i, r := range rows {
		if p.GetY()+5.5 > 297-margin-5 {
			p.AddPage()
			header()
			p.SetFont(font, "", 8.5)
		}
		p.SetFillColor(248, 250, 252)
		p.SetTextColor(30, 41, 59)
		for j, c := range cols {
			v := ""
			if j < len(r) {
				v = r[j]
			}
			p.CellFormat(c.width*d.w, 5.5, d.fit(v, c.width*d.w), "", 0, c.align, i%2 == 1, 0, "")
		}
		p.Ln(-1)
	}
}

func kwh(f float64) string {
	switch {
	case f == 0:
		return "0"
	case math.Abs(f) >= 100:
		return fmt.Sprintf("%.0f", f)
	case math.Abs(f) >= 10:
		return fmt.Sprintf("%.1f", f)
	}
	return fmt.Sprintf("%.2f", f)
}

func (d *doc) money(f *float64) string {
	if f == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f %s", *f, d.src.Currency)
}

func (d *doc) energy(ctx context.Context, from, to time.Time) error {
	d.heading("Energy")
	if d.src.Energy == nil {
		d.note("Energy accounting is not running.")
		return nil
	}
	// The chart's bars: hours for a day or two, days up to two months,
	// months beyond.
	step := "1d"
	switch span := to.Sub(from); {
	case span <= 49*time.Hour:
		step = "1h"
	case span > 62*24*time.Hour:
		step = "1mo"
	}
	res, err := d.src.Energy.Query(ctx, energy.Query{From: from, To: to, Step: step, Loc: d.loc})
	if err != nil {
		return err
	}
	var rows [][]string
	found := false
	for _, s := range res.Series {
		if len(s.Buckets) == 0 {
			continue
		}
		found = true
		slots, expected, partial := 0, 0, false
		for _, b := range s.Buckets {
			slots += b.Slots
			expected += b.Expected
			partial = partial || b.Partial || b.Recovered
		}
		cover := "—"
		if expected > 0 {
			cover = fmt.Sprintf("%.0f %%", 100*float64(min(slots, expected))/float64(expected))
			if partial {
				cover += " *"
			}
		}
		cost := "—"
		if s.Meter.Group == "grid" {
			cost = d.money(s.Cost)
		}
		rows = append(rows, []string{s.Meter.Name, config.EnergyGroups[s.Meter.Group], kwh(s.Energy), kwh(s.ReturnEnergy), cost, cover})
	}
	if !found {
		d.note("No energy was accounted in the period.")
		return nil
	}
	d.table([]column{{"Meter", 0.32, "L"}, {"Group", 0.14, "L"}, {"Energy kWh", 0.13, "R"}, {"Return kWh", 0.13, "R"},
		{"Cost", 0.14, "R"}, {"Slots", 0.14, "R"}}, rows)
	d.note("Energy is the main direction: grid import, battery charge, production, consumption; return is the other. Cost is the " +
		"import at the grid tariff less the export at the feed-in tariff of each 15-minute slot, where a tariff was known. " +
		"Slots is the share of the period's 15-minute slots stored; * marks slots with a gap or with energy from before them.")
	d.chart(res)
	return nil
}

// chart draws the period's energy by group, a bar per day (or month).
func (d *doc) chart(res *energy.Result) {
	type serie struct {
		name   string
		color  [3]int
		values map[int64]float64
	}
	groups := []struct {
		group  string
		ret    bool
		name   string
		colour [3]int
	}{
		{"grid", false, "Grid import", [3]int{220, 38, 38}},
		{"grid", true, "Grid export", [3]int{22, 163, 74}},
		{"pv", false, "PV", [3]int{234, 179, 8}},
		{"home", false, "Consumption", [3]int{37, 99, 235}},
		{"facility", false, "Facility", [3]int{124, 58, 237}},
		{"ev", false, "EV charging", [3]int{8, 145, 178}},
	}
	var series []serie
	var buckets []int64
	seen := map[int64]bool{}
	for _, g := range groups {
		vals := map[int64]float64{}
		total := 0.0
		for _, s := range res.Series {
			if s.Meter.Group != g.group {
				continue
			}
			for _, b := range s.Buckets {
				v := b.Energy
				if g.ret {
					v = b.ReturnEnergy
				}
				vals[b.TS] += v
				total += v
				if !seen[b.TS] {
					seen[b.TS] = true
					buckets = append(buckets, b.TS)
				}
			}
		}
		if total > 0 {
			series = append(series, serie{g.name, g.colour, vals})
		}
	}
	if len(series) == 0 || len(buckets) == 0 {
		return
	}
	slices.Sort(buckets)
	top := 0.0
	for _, s := range series {
		for _, v := range s.values {
			top = max(top, v)
		}
	}
	p := d.pdf
	if p.GetY() > 297-margin-80 {
		p.AddPage()
	}
	x0, y0, w, h := margin+12, p.GetY()+4, d.w-12, 55.0
	p.SetDrawColor(148, 163, 184)
	p.SetLineWidth(0.2)
	p.Line(x0, y0+h, x0+w, y0+h)
	p.SetFont(font, "", 7)
	p.SetTextColor(71, 85, 105)
	for i := 0; i <= 4; i++ {
		y := y0 + h - h*float64(i)/4
		p.SetXY(margin-2, y-2)
		p.CellFormat(13, 4, kwh(top*float64(i)/4), "", 0, "R", false, 0, "")
		if i > 0 {
			p.SetDrawColor(226, 232, 240)
			p.Line(x0, y, x0+w, y)
		}
	}
	// One slot per bucket of the period, not only those with energy.
	if res.Step == "1h" || res.Step == "1d" {
		buckets = buckets[:0]
		for t := res.From; t.Before(res.To); t = energy.Next(t, res.Step, d.loc) {
			buckets = append(buckets, t.UnixMilli())
		}
	}
	slot := w / float64(len(buckets))
	bar := min(slot*0.8/float64(len(series)), 10)
	for i, ts := range buckets {
		for j, s := range series {
			v := s.values[ts]
			if v <= 0 || top <= 0 {
				continue
			}
			bh := h * v / top
			p.SetFillColor(s.color[0], s.color[1], s.color[2])
			off := (slot - bar*float64(len(series))) / 2
			p.Rect(x0+float64(i)*slot+off+float64(j)*bar, y0+h-bh, bar, bh, "F")
		}
		if len(buckets) <= 16 || i%int(math.Ceil(float64(len(buckets))/16)) == 0 {
			lt := time.UnixMilli(ts).In(d.loc)
			label := lt.Format("02")
			switch res.Step {
			case "1h":
				label = lt.Format("15h")
			case "1mo":
				label = lt.Format("Jan")
			}
			p.SetXY(x0+float64(i)*slot, y0+h+0.5)
			p.CellFormat(slot, 4, label, "", 0, "C", false, 0, "")
		}
	}
	// Legend.
	p.SetXY(x0, y0+h+6)
	for _, s := range series {
		p.SetFillColor(s.color[0], s.color[1], s.color[2])
		p.Rect(p.GetX(), p.GetY()+1, 3, 3, "F")
		p.SetX(p.GetX() + 4)
		p.CellFormat(p.GetStringWidth(s.name)+6, 5, s.name, "", 0, "L", false, 0, "")
	}
	unit := map[string]string{"1h": "hour", "1d": "day", "1mo": "month"}[res.Step]
	p.CellFormat(0, 5, "kWh per "+unit, "", 1, "R", false, 0, "")
	p.SetY(y0 + h + 13)
}

// summary is a point's statistics over the period, if it has samples.
func (d *doc) summary(ctx context.Context, key model.PointKey, from, to time.Time, above *float64) (historian.Summary, bool, error) {
	if d.src.Historian == nil || key == "" {
		return historian.Summary{}, false, nil
	}
	return d.src.Historian.Summarize(ctx, key, from, to, above)
}

func num(f float64) string {
	if math.Abs(f) >= 100 {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.1f", f)
}

// warningAbove finds the warning limit of a high alarm on a point.
func (d *doc) warningAbove(key string) *float64 {
	for _, a := range d.src.Config.Alarms {
		if a.Point == key && a.High != nil && a.High.Warning != nil {
			w := *a.High.Warning
			return &w
		}
	}
	return nil
}

func (d *doc) environment(ctx context.Context, from, to time.Time) error {
	env := d.src.Config.EnvMon
	if env == nil || len(env.Zones) == 0 {
		return nil
	}
	d.heading("Environment")
	var rows [][]string
	for _, z := range env.Zones {
		for _, m := range []struct{ what, key, unit string }{{"Temperature", z.Temperature, "°C"}, {"Humidity", z.Humidity, "% RH"}} {
			if m.key == "" {
				continue
			}
			th := d.warningAbove(m.key)
			st, ok, err := d.summary(ctx, model.PointKey(m.key), from, to, th)
			if err != nil {
				return err
			}
			if !ok {
				rows = append(rows, []string{z.Name, m.what + " " + m.unit, "no data", "", "", ""})
				continue
			}
			over := "—"
			if th != nil {
				over = fmt.Sprintf("%d min > %s", st.MinutesAbove, num(*th))
			}
			rows = append(rows, []string{z.Name, m.what + " " + m.unit, num(st.Min), num(st.Mean), num(st.Max), over})
		}
	}
	if env.PUE != nil {
		st, ok, err := d.summary(ctx, envmon.KeyPUE, from, to, nil)
		if err != nil {
			return err
		}
		if ok {
			rows = append(rows, []string{"Site", "PUE", fmt.Sprintf("%.2f", st.Min), fmt.Sprintf("%.2f", st.Mean), fmt.Sprintf("%.2f", st.Max), "—"})
		}
	}
	d.table([]column{{"Zone", 0.26, "L"}, {"Measure", 0.18, "L"}, {"Min", 0.11, "R"}, {"Mean", 0.11, "R"}, {"Max", 0.11, "R"},
		{"Over the warning", 0.23, "R"}}, rows)
	d.note("From the historian, minute by minute. Over the warning counts the minutes whose highest value passed the warning " +
		"limit of a high alarm on the point.")
	return nil
}

func (d *doc) availability(ctx context.Context, from, to time.Time) error {
	d.heading("Communication availability")
	end := to
	if now := d.src.Now(); now.Before(end) {
		end = now
	}
	minutes := end.Sub(from).Minutes()
	var rows [][]string
	for _, dev := range d.src.Config.Devices {
		if dev.Disabled {
			continue
		}
		name := dev.Name
		if name == "" {
			name = dev.ID
		}
		if minutes <= 0 {
			continue
		}
		st, ok, err := d.summary(ctx, model.Key(dev.ID, collector.QtyOnline), from, end, nil)
		if err != nil {
			return err
		}
		if !ok || st.Minutes == 0 {
			rows = append(rows, []string{name, dev.Driver, "no data", "0 %"})
			continue
		}
		rows = append(rows, []string{name, dev.Driver, fmt.Sprintf("%.2f %%", 100*st.Share/float64(st.Minutes)),
			fmt.Sprintf("%.1f %%", math.Min(100, 100*float64(st.Minutes)/minutes))})
	}
	if len(rows) == 0 {
		d.note("No devices are configured.")
		return nil
	}
	d.table([]column{{"Device", 0.45, "L"}, {"Driver", 0.17, "L"}, {"Answering", 0.19, "R"}, {"Recorded", 0.19, "R"}}, rows)
	d.note("Answering is the share of the recorded minutes in which the device answered its polls, from its comm.online point. " +
		"Recorded is the share of the period dc-ems was running and recording it.")
	return nil
}

func (d *doc) alarms(ctx context.Context, from, to time.Time) error {
	if d.src.Alarms == nil {
		return nil
	}
	d.heading("Alarms")
	list, err := d.src.Alarms.History(ctx, alarm.HistoryFilter{From: from, To: to, Limit: 100000})
	if err != nil {
		return err
	}
	counts := map[alarm.Severity]int{}
	for _, a := range list {
		counts[a.Severity]++
	}
	d.note(fmt.Sprintf("%d alarms were raised: %d critical, %d warning.", len(list), counts[alarm.Critical], counts[alarm.Warning]))
	if len(list) == 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].RaisedAt.Before(list[j].RaisedAt) })
	var rows [][]string
	for i, a := range list {
		if i == maxAlarmRows {
			break
		}
		cleared := "active"
		if a.ClearedAt != nil {
			cleared = d.when(*a.ClearedAt)
		}
		ack := a.AckedBy
		if ack == "" && a.AckedAt == nil {
			ack = "—"
		}
		rows = append(rows, []string{d.when(a.RaisedAt), cleared, string(a.Severity), a.Name, ack})
	}
	d.table([]column{{"Raised", 0.17, "L"}, {"Cleared", 0.17, "L"}, {"Severity", 0.1, "L"}, {"Alarm", 0.4, "L"}, {"Acknowledged by", 0.16, "L"}}, rows)
	if len(list) > maxAlarmRows {
		d.note(fmt.Sprintf("The first %d of %d are listed; the alarm history has them all.", maxAlarmRows, len(list)))
	}
	return nil
}

func (d *doc) notifications(ctx context.Context, from, to time.Time) error {
	if d.src.Notifications == nil {
		return nil
	}
	d.heading("Notifications")
	list, err := d.src.Notifications.List(ctx, notification.Filter{From: from, To: to, Limit: 100000})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		d.note("No notifications were sent.")
		return nil
	}
	type cs struct{ channel, status string }
	counts := map[cs]int{}
	for _, n := range list {
		counts[cs{n.Channel, n.Status}]++
	}
	keys := make([]cs, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].channel != keys[j].channel {
			return keys[i].channel < keys[j].channel
		}
		return keys[i].status < keys[j].status
	})
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %s: %d", k.channel, k.status, counts[k]))
	}
	d.note(fmt.Sprintf("%d notifications. %s.", len(list), strings.Join(parts, "; ")))
	sort.Slice(list, func(i, j int) bool { return list[i].Time.Before(list[j].Time) })
	var rows [][]string
	for i, n := range list {
		if i == maxNotifyRows {
			break
		}
		rows = append(rows, []string{d.when(n.Time), n.Channel, n.Status, n.Subject})
	}
	d.table([]column{{"Time", 0.17, "L"}, {"Channel", 0.17, "L"}, {"Status", 0.12, "L"}, {"Subject", 0.54, "L"}}, rows)
	if len(list) > maxNotifyRows {
		d.note(fmt.Sprintf("The first %d of %d are listed.", maxNotifyRows, len(list)))
	}
	return nil
}

func (d *doc) commands(ctx context.Context, from, to time.Time) error {
	if d.src.Commands == nil {
		return nil
	}
	d.heading("Commands")
	list, err := d.src.Commands.List(ctx, command.Filter{From: from, To: to, Limit: 100000})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		d.note("No commands were sent.")
		return nil
	}
	byStatus := map[string]int{}
	for _, c := range list {
		byStatus[c.Status]++
	}
	statuses := make([]string, 0, len(byStatus))
	for s := range byStatus {
		statuses = append(statuses, s)
	}
	slices.Sort(statuses)
	var parts []string
	for _, s := range statuses {
		parts = append(parts, fmt.Sprintf("%s %d", s, byStatus[s]))
	}
	d.note(fmt.Sprintf("%d commands, by users, timers, plans and circuits: %s.", len(list), strings.Join(parts, ", ")))
	sort.Slice(list, func(i, j int) bool { return list[i].Time.Before(list[j].Time) })
	var rows [][]string
	for i, c := range list {
		if i == maxCommandRows {
			break
		}
		rows = append(rows, []string{d.when(c.Time), c.User, c.Action, c.Target, c.Status})
	}
	d.table([]column{{"Time", 0.17, "L"}, {"By", 0.2, "L"}, {"Action", 0.25, "L"}, {"Target", 0.22, "L"}, {"Status", 0.16, "L"}}, rows)
	if len(list) > maxCommandRows {
		d.note(fmt.Sprintf("The first %d of %d are listed; the command log has them all.", maxCommandRows, len(list)))
	}
	return nil
}
