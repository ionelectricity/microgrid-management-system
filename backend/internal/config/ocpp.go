package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// DriverOCPP is a charge point that connects to dc-ems's OCPP 1.6J central
// system.
const DriverOCPP = "ocpp"

// OCPP runs the OCPP 1.6J central system that charge points connect to.
type OCPP struct {
	// Listen are host:port addresses on the plant LAN, as server.listen;
	// never every interface unless server.allow_wildcard.
	Listen []string `yaml:"listen"`
	// Path is where stations connect, followed by their identity:
	// ws://<listen>/ocpp/<station_id>. Default /ocpp/.
	Path string `yaml:"path"`
	// TLS serves wss:// with the server's certificate. Off by default:
	// many charge points only speak ws:// on a LAN, or need a
	// certificate they trust.
	TLS bool `yaml:"tls"`
	// Heartbeat is the interval stations are given at boot. Default 60s.
	Heartbeat Duration `yaml:"heartbeat"`
	// MeterInterval is set as the stations' MeterValueSampleInterval
	// when they connect. Default 10s; 0s leaves the station's own.
	MeterInterval *Duration `yaml:"meter_interval"`
}

// OCPPDevice is a charge point.
type OCPPDevice struct {
	// StationID is the charge point's identity, the last part of the URL
	// it connects to. Default the device id.
	StationID string `yaml:"station_id"`
	// PasswordSecret names the secret holding the station's password for
	// HTTP basic authentication (OCPP 1.6 security profiles 1 and 2),
	// with the identity as the user name. Without it the station is let
	// in by its identity alone: on a LAN of trusted stations only.
	PasswordSecret string `yaml:"password_secret"`
	// Connectors is the number of connectors. Default 1.
	Connectors int `yaml:"connectors"`
	// IDTag is the id tag of remote starts. Default dc-ems.
	IDTag string `yaml:"id_tag"`
	// AuthorizedTags are the id tags accepted at the station (cards,
	// apps). Empty accepts every tag.
	AuthorizedTags []string `yaml:"authorized_tags"`
	// MinCurrent and MaxCurrent bound the current limit, in A. Default
	// 6 and 32; a limit of 0 pauses charging.
	MinCurrent float64 `yaml:"min_current"`
	MaxCurrent float64 `yaml:"max_current"`
	// Phases is 1 or 3 (default), for the power of a current limit.
	Phases int `yaml:"phases"`
	// RateUnit is the unit of charging profiles: A (default) or W, for
	// stations that only take watts.
	RateUnit string `yaml:"rate_unit"`
	// Measurands, if set, is written to the station's
	// MeterValuesSampledData when it connects, such as
	// "Energy.Active.Import.Register,Power.Active.Import,Current.Import,Voltage,SoC".
	Measurands string `yaml:"measurands"`
}

var stationID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,48}$`)

func (o *OCPP) validate(v *validator, allowWildcard bool) {
	checkListen(v, "ocpp.listen", o.Listen, allowWildcard)
	if o.Path == "" {
		o.Path = "/ocpp/"
	}
	if !strings.HasPrefix(o.Path, "/") || !strings.HasSuffix(o.Path, "/") {
		v.add("ocpp.path", "must start and end with /, for example /ocpp/")
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = Duration(time.Minute)
	}
	if o.Heartbeat.D() < 10*time.Second || o.Heartbeat.D() > 24*time.Hour {
		v.add("ocpp.heartbeat", "must be 10s to 24h")
	}
	if o.MeterInterval == nil {
		d := Duration(10 * time.Second)
		o.MeterInterval = &d
	}
	if m := o.MeterInterval.D(); m < 0 || m > time.Hour || m%time.Second != 0 {
		v.add("ocpp.meter_interval", "must be whole seconds, 0s to 1h")
	}
}

func (o *OCPPDevice) validate(v *validator, p, id string) {
	if o.StationID == "" {
		o.StationID = id
	}
	if !stationID.MatchString(o.StationID) {
		v.add(p+".station_id", "must be 1-48 characters from A-Z, a-z, 0-9, '.', '_', ':' and '-'")
	}
	if o.Connectors == 0 {
		o.Connectors = 1
	}
	if o.Connectors < 1 || o.Connectors > 10 {
		v.add(p+".connectors", "must be 1-10")
	}
	if o.IDTag == "" {
		o.IDTag = "dc-ems"
	}
	if len(o.IDTag) > 20 {
		v.add(p+".id_tag", "has at most 20 characters (OCPP IdToken)")
	}
	for i, t := range o.AuthorizedTags {
		if t == "" || len(t) > 20 {
			v.add(fmt.Sprintf("%s.authorized_tags[%d]", p, i), "must be 1-20 characters")
		}
	}
	if o.MinCurrent == 0 {
		o.MinCurrent = 6
	}
	if o.MaxCurrent == 0 {
		o.MaxCurrent = 32
	}
	if o.MinCurrent < 0 || o.MaxCurrent > 500 || o.MinCurrent > o.MaxCurrent {
		v.add(p, "min_current and max_current must satisfy 0 <= min <= max <= 500 A")
	}
	if o.Phases == 0 {
		o.Phases = 3
	}
	if o.Phases != 1 && o.Phases != 3 {
		v.add(p+".phases", "must be 1 or 3")
	}
	switch o.RateUnit {
	case "":
		o.RateUnit = "A"
	case "A", "W":
	default:
		v.add(p+".rate_unit", "must be A or W")
	}
}
