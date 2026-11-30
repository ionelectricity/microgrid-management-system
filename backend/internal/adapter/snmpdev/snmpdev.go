// Package snmpdev is the adapter for devices read over SNMP, such as UPSs,
// rectifiers (PSUs) and PDUs, described by an OID map file. It is
// read-only: the EMS does not switch anything over SNMP.
//
// The OIDs are fetched with GET in requests of up to 20 variables. An
// object the device does not have turns its point bad; a timeout fails the
// poll and the collector handles the communication loss.
package snmpdev

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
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
	id      string
	cfg     *config.SNMPDevice
	root    *config.Config
	m       *config.OIDMap
	timeout time.Duration
	g       *gosnmp.GoSNMP
	oids    []string
	byOID   map[string][]*config.OIDPoint
	now     func() time.Time
}

// New returns the adapter for a device.
func New(d *config.Device, root *config.Config) (*Device, error) {
	if d.SNMP == nil || d.SNMP.OIDMap == nil {
		return nil, errors.New("snmp device without an OID map")
	}
	dev := &Device{id: d.ID, cfg: d.SNMP, root: root, m: d.SNMP.OIDMap, timeout: d.Timeout.D(), byOID: map[string][]*config.OIDPoint{}, now: time.Now}
	for i := range dev.m.Points {
		p := &dev.m.Points[i]
		o := "." + strings.TrimPrefix(p.OID, ".")
		if _, dup := dev.byOID[o]; !dup {
			dev.oids = append(dev.oids, o)
		}
		dev.byOID[o] = append(dev.byOID[o], p)
	}
	return dev, nil
}

// Points implements adapter.Adapter.
func (d *Device) Points() []model.PointMeta { return d.m.Meta(d.id) }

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
	_, err = d.read(ctx, d.oids[:1])
	return err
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
	out := make([]model.Sample, 0, len(d.m.Points))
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
	if missing == len(d.m.Points) {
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
	return model.Number(n*p.Scale + p.Offset), true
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
