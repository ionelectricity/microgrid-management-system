// Package snmpdev is the adapter for devices read over SNMP, such as UPSs,
// rectifiers (PSUs) and PDUs, described by an OID map file. It is
// read-only: the EMS does not switch anything over SNMP.
//
// The OIDs are fetched with GET in requests of up to 20 variables. An
// object the device does not have turns its point bad; a timeout fails the
// poll and the collector handles the communication loss.
//
// Tables (a PDU's phases, banks, outlets and probes) are walked when the
// device connects: every row found gives a point per mapped column, named
// from the row's index, and the row labels, decimal digits and °F
// settings are read then. A reconnect walks them again.
package snmpdev

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

const chunk = 20

// Device is the adapter.
type Device struct {
	id       string
	cfg      *config.SNMPDevice
	root     *config.Config
	m        *config.OIDMap
	timeout  time.Duration
	g        *gosnmp.GoSNMP
	points   []*config.OIDPoint // the map's points, then the table rows'
	oids     []string
	byOID    map[string][]*config.OIDPoint
	now      func() time.Time
	describe func([]model.PointMeta)
	// skipped counts the table points left out by their require filter.
	skipped int
}

var (
	_ adapter.Adapter    = (*Device)(nil)
	_ adapter.Discoverer = (*Device)(nil)
)

// New returns the adapter for a device.
func New(d *config.Device, root *config.Config) (*Device, error) {
	if d.SNMP == nil || d.SNMP.OIDMap == nil {
		return nil, errors.New("snmp device without an OID map")
	}
	dev := &Device{id: d.ID, cfg: d.SNMP, root: root, m: d.SNMP.OIDMap, timeout: d.Timeout.D(), now: time.Now}
	for i := range dev.m.Points {
		dev.points = append(dev.points, &dev.m.Points[i])
	}
	dev.index()
	return dev, nil
}

// index builds the OID list from the points.
func (d *Device) index() {
	d.oids, d.byOID = nil, map[string][]*config.OIDPoint{}
	for _, p := range d.points {
		o := "." + strings.TrimPrefix(p.OID, ".")
		if _, dup := d.byOID[o]; !dup {
			d.oids = append(d.oids, o)
		}
		d.byOID[o] = append(d.byOID[o], p)
	}
}

// Points implements adapter.Adapter: the map's points; table rows are
// described once they are found.
func (d *Device) Points() []model.PointMeta { return d.m.Meta(d.id) }

// OnDiscover implements adapter.Discoverer.
func (d *Device) OnDiscover(fn func([]model.PointMeta)) { d.describe = fn }

func (d *Device) meta() []model.PointMeta {
	m := &config.OIDMap{}
	for _, p := range d.points {
		m.Points = append(m.Points, *p)
	}
	return m.Meta(d.id)
}

// Actions implements adapter.Adapter.
func (d *Device) Actions() []adapter.Action { return nil }

var authProtos = map[string]gosnmp.SnmpV3AuthProtocol{
	"md5": gosnmp.MD5, "sha": gosnmp.SHA, "sha224": gosnmp.SHA224, "sha256": gosnmp.SHA256, "sha384": gosnmp.SHA384, "sha512": gosnmp.SHA512,
}

var privProtos = map[string]gosnmp.SnmpV3PrivProtocol{
	"none": gosnmp.NoPriv, "des": gosnmp.DES, "aes": gosnmp.AES, "aes192": gosnmp.AES192, "aes256": gosnmp.AES256,
	"aes192c": gosnmp.AES192C, "aes256c": gosnmp.AES256C,
}

// Connect implements adapter.Adapter.
func (d *Device) Connect(ctx context.Context) error {
	if d.g != nil && d.g.Conn != nil {
		_ = d.g.Conn.Close()
	}
	host, port := d.cfg.Target, "161"
	if h, p, err := net.SplitHostPort(d.cfg.Target); err == nil {
		host, port = h, p
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return fmt.Errorf("snmp target %q: bad port", d.cfg.Target)
	}
	g := &gosnmp.GoSNMP{Target: host, Port: uint16(n), Transport: "udp", Timeout: d.timeout, Retries: d.cfg.Retries,
		MaxOids: chunk, ExponentialTimeout: false}
	switch d.cfg.Version {
	case "v1":
		g.Version, g.Community = gosnmp.Version1, d.root.Secret(d.cfg.CommunitySecret)
	case "v2c":
		g.Version, g.Community = gosnmp.Version2c, d.root.Secret(d.cfg.CommunitySecret)
	case "v3":
		u := d.cfg.User
		g.Version, g.SecurityModel = gosnmp.Version3, gosnmp.UserSecurityModel
		g.MsgFlags = gosnmp.AuthPriv
		if u.Priv == "none" {
			g.MsgFlags = gosnmp.AuthNoPriv
		}
		sp := &gosnmp.UsmSecurityParameters{UserName: u.Name, AuthenticationProtocol: authProtos[u.Auth],
			AuthenticationPassphrase: d.root.Secret(u.AuthSecret), PrivacyProtocol: privProtos[u.Priv]}
		if u.Priv != "none" {
			sp.PrivacyPassphrase = d.root.Secret(u.PrivSecret)
		}
		g.SecurityParameters = sp
	}
	if err := g.Connect(); err != nil {
		return err
	}
	d.g = g
	// One read proves the device answers with these credentials.
	if len(d.m.Points) > 0 {
		if _, err := d.read(ctx, []string{"." + strings.TrimPrefix(d.m.Points[0].OID, ".")}); err != nil {
			return err
		}
	}
	if len(d.m.Tables) == 0 {
		return nil
	}
	if err := d.discover(ctx); err != nil {
		return err
	}
	if d.describe != nil {
		d.describe(d.meta())
	}
	return nil
}

// discover walks the tables and makes the row points.
func (d *Device) discover(ctx context.Context) error {
	points := make([]*config.OIDPoint, 0, len(d.m.Points))
	for i := range d.m.Points {
		points = append(points, &d.m.Points[i])
	}
	type pending struct {
		p          *config.OIDPoint
		label      string // OID of the row label
		nameTmpl   string
		row        config.RowValues
		digits     string // OID of the decimal digits
		fahrenheit string // OID of the °F switch
		fValue     int
		require    map[string][]int // OID -> accepted values
	}
	var todo []pending
	seen := map[string]bool{}
	rowsFound := 0
	for ti := range d.m.Tables {
		t := &d.m.Tables[ti]
		entry := "." + strings.TrimPrefix(t.Entry, ".")
		rows, err := d.walk(ctx, entry+"."+strconv.Itoa(t.Walk), t.MaxRows)
		if err != nil {
			return fmt.Errorf("table %s: %w", t.Name, err)
		}
		for _, row := range rows {
			if !row.Matches(t.Where) {
				continue
			}
			rowsFound++
			for ci := range t.Columns {
				c := &t.Columns[ci]
				if !row.Matches(c.Where) {
					continue
				}
				q := row.Expand(c.Quantity, "")
				if seen[q] {
					continue // the first table that names a quantity wins
				}
				seen[q] = true
				p := &config.OIDPoint{Quantity: q, Unit: c.Unit, OID: entry + "." + strconv.Itoa(c.Column) + "." + row.Pick(nil),
					Type: c.Type, Scale: c.Scale, Offset: c.Offset, States: c.States, True: c.True,
					Invalid: c.Invalid, InvalidBelow: c.InvalidBelow}
				w := pending{p: p, nameTmpl: c.Name, row: row}
				for _, r := range c.Require {
					inst := "0"
					if len(r.Index) > 0 {
						inst = row.Pick(r.Index)
					}
					if w.require == nil {
						w.require = map[string][]int{}
					}
					w.require["."+strings.TrimPrefix(r.OID, ".")+"."+inst] = r.Equals
				}
				if t.Label != "" {
					w.label = "." + strings.TrimPrefix(t.Label, ".") + "." + row.Pick(t.LabelIndex)
				}
				if c.Digits != "" {
					w.digits = "." + strings.TrimPrefix(c.Digits, ".") + "." + row.Pick(nil)
				}
				if f := c.Fahrenheit; f != nil {
					inst := "0"
					if len(f.Index) > 0 {
						inst = row.Pick(f.Index)
					}
					w.fahrenheit, w.fValue = "."+strings.TrimPrefix(f.OID, ".")+"."+inst, f.Value
				}
				todo = append(todo, w)
			}
		}
	}
	// Labels, decimal digits and unit switches are read once.
	var extra []string
	have := map[string]bool{}
	for _, w := range todo {
		objs := []string{w.label, w.digits, w.fahrenheit}
		for o := range w.require {
			objs = append(objs, o)
		}
		for _, o := range objs {
			if o != "" && !have[o] {
				have[o] = true
				extra = append(extra, o)
			}
		}
	}
	values := map[string]gosnmp.SnmpPDU{}
	for i := 0; i < len(extra); i += chunk {
		vars, err := d.read(ctx, extra[i:min(i+chunk, len(extra))])
		if err != nil {
			return err
		}
		for _, v := range vars {
			values["."+strings.TrimPrefix(v.Name, ".")] = v
		}
	}
	number := func(o string) (float64, bool) {
		v, ok := values[o]
		if !ok {
			return 0, false
		}
		f, ok := decode(&config.OIDPoint{Type: "number", Scale: 1}, v)
		if !ok {
			return 0, false
		}
		n, ok := f.Float()
		return n, ok
	}
	skipped := 0
	for _, w := range todo {
		if !meets(w.require, number) {
			skipped++
			continue
		}
		label := ""
		if w.label != "" {
			if v, ok := values[w.label]; ok {
				s, _ := decode(&config.OIDPoint{Type: "string"}, v)
				label = s.Text()
			}
		}
		if label == "" {
			// An unnamed row is called by the last part of its index,
			// the outlet or phase number.
			label = strconv.FormatUint(uint64(w.row[len(w.row)-1]), 10)
		}
		w.p.Name = w.row.Expand(w.nameTmpl, label)
		if w.p.Name == "" {
			w.p.Name = w.p.Quantity
		}
		if w.digits != "" {
			if n, ok := number(w.digits); ok && n >= 0 && n <= 9 {
				w.p.Scale /= math.Pow(10, n)
			}
		}
		if w.fahrenheit != "" {
			if n, ok := number(w.fahrenheit); ok && int(n) == w.fValue {
				w.p.FromFahrenheit, w.p.Unit = true, "°C"
			}
		}
		points = append(points, w.p)
	}
	d.points = points
	d.index()
	d.skipped = skipped
	if rowsFound == 0 && len(d.m.Points) == 0 {
		return errors.New("the device has none of the map's tables; check the OID map and the SNMP view of this community or user")
	}
	return nil
}

// meets reports whether every required object has an accepted value.
func meets(req map[string][]int, number func(string) (float64, bool)) bool {
	for o, accept := range req {
		n, ok := number(o)
		if !ok || !slices.Contains(accept, int(n)) {
			return false
		}
	}
	return true
}

// walk returns the index parts of the rows under a column.
func (d *Device) walk(ctx context.Context, column string, maxRows int) ([]config.RowValues, error) {
	d.g.Context = ctx
	var out []config.RowValues
	prefix := column + "."
	visit := func(v gosnmp.SnmpPDU) error {
		name := "." + strings.TrimPrefix(v.Name, ".")
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok || len(out) >= maxRows {
			return nil
		}
		parts := strings.Split(rest, ".")
		row := make(config.RowValues, 0, len(parts))
		for _, p := range parts {
			n, err := strconv.ParseUint(p, 10, 32)
			if err != nil {
				return nil
			}
			row = append(row, uint32(n))
		}
		out = append(out, row)
		return nil
	}
	var err error
	if d.g.Version == gosnmp.Version1 {
		err = d.g.Walk(column, visit)
	} else {
		err = d.g.BulkWalk(column, visit)
	}
	return out, err
}

func (d *Device) read(ctx context.Context, oids []string) ([]gosnmp.SnmpPDU, error) {
	d.g.Context = ctx
	res, err := d.g.Get(oids)
	if err != nil {
		return nil, err
	}
	if res.Error != gosnmp.NoError {
		if res.Error == gosnmp.NoSuchName && d.cfg.Version == "v1" {
			// v1 fails the whole request for one missing object: read
			// one by one.
			out := make([]gosnmp.SnmpPDU, 0, len(oids))
			for _, o := range oids {
				r, err := d.g.Get([]string{o})
				if err != nil {
					return nil, err
				}
				if r.Error != gosnmp.NoError || len(r.Variables) == 0 {
					out = append(out, gosnmp.SnmpPDU{Name: o, Type: gosnmp.NoSuchObject})
					continue
				}
				out = append(out, r.Variables[0])
			}
			return out, nil
		}
		return nil, fmt.Errorf("the device answered %s", res.Error)
	}
	return res.Variables, nil
}

// Poll implements adapter.Adapter.
func (d *Device) Poll(ctx context.Context) ([]model.Sample, error) {
	if d.g == nil {
		return nil, errors.New("not connected")
	}
	at := d.now()
	out := make([]model.Sample, 0, len(d.points))
	missing := 0
	for i := 0; i < len(d.oids); i += chunk {
		part := d.oids[i:min(i+chunk, len(d.oids))]
		vars, err := d.read(ctx, part)
		if err != nil {
			return nil, err
		}
		for _, v := range vars {
			name := "." + strings.TrimPrefix(v.Name, ".")
			for _, p := range d.byOID[name] {
				val, ok := decode(p, v)
				q := model.QualityGood
				if !ok {
					q = model.QualityBad
					missing++
				}
				out = append(out, model.Sample{Key: model.Key(d.id, p.Quantity), Value: val, Time: at, Quality: q})
			}
		}
	}
	if missing == len(d.points) && missing > 0 {
		return out, errors.New("the device has none of the map's objects; check the OID map and the SNMP view of this community or user")
	}
	return out, nil
}

// decode converts an SNMP value to a point value.
func decode(p *config.OIDPoint, v gosnmp.SnmpPDU) (model.Value, bool) {
	bad := model.Number(math.NaN())
	if p.Type == "string" || p.Type == "enum" {
		bad = model.String("")
	}
	var n float64
	switch v.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return bad, false
	case gosnmp.OctetString:
		s := strings.TrimSpace(string(octets(v.Value)))
		if p.Type == "string" {
			return model.String(s), true
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return bad, false
		}
		n = f
	case gosnmp.OpaqueFloat:
		f, ok := v.Value.(float32)
		if !ok {
			return bad, false
		}
		n = float64(f)
	case gosnmp.OpaqueDouble:
		f, ok := v.Value.(float64)
		if !ok {
			return bad, false
		}
		n = f
	default:
		b := gosnmp.ToBigInt(v.Value)
		if b == nil {
			return bad, false
		}
		n, _ = new(big.Float).SetInt(b).Float64()
	}
	if slices.Contains(p.Invalid, int64(n)) || (p.InvalidBelow != nil && n < *p.InvalidBelow) {
		return bad, false
	}
	switch p.Type {
	case "bool":
		for _, t := range p.True {
			if float64(t) == n {
				return model.Bool(true), true
			}
		}
		return model.Bool(false), true
	case "enum":
		if s, ok := p.States[int(n)]; ok {
			return model.String(s), true
		}
		return model.String(fmt.Sprintf("value %d", int(n))), true
	case "string":
		return model.String(strconv.FormatFloat(n, 'g', -1, 64)), true
	}
	val := n*p.Scale + p.Offset
	if p.FromFahrenheit {
		val = math.Round((val-32)*5/9*100) / 100
	}
	return model.Number(val), true
}

func octets(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	}
	return nil
}

// Execute implements adapter.Adapter: SNMP devices are read-only here.
func (d *Device) Execute(context.Context, adapter.Command) (adapter.Result, error) {
	return adapter.Result{}, adapter.ErrUnsupported
}

// Close implements adapter.Adapter.
func (d *Device) Close() error {
	if d.g == nil || d.g.Conn == nil {
		return nil
	}
	err := d.g.Conn.Close()
	d.g = nil
	return err
}
