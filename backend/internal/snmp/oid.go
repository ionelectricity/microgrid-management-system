// Package snmp is dc-ems's SNMP side.
//
// The agent answers SNMP managers, read-only, over v2c (communities) and
// v3 (USM users): the SNMPv2-MIB system group, the ENTITY-MIB physical
// table and ENTITY-SENSOR-MIB rows for every numeric and boolean point with
// a standard sensor type, and SEMITRONICA-DC-EMS-MIB (deploy/mibs) under
// the company's enterprise number 67518 with every point, the active
// alarms and the audit chain head. That is the EMS as a gateway that other
// platforms read through standard OIDs (tender item 16).
//
// The trap receiver journals every notification it accepts and turns
// chosen ones into points (true while the condition holds), on which
// ordinary alarm rules act. The trap sender is a notification channel.
package snmp

import (
	"slices"
	"strconv"
	"strings"
)

// OID is an object identifier.
type OID []uint32

// ParseOID reads a dotted OID, with or without a leading dot.
func ParseOID(s string) (OID, error) {
	s = strings.TrimPrefix(s, ".")
	parts := strings.Split(s, ".")
	out := make(OID, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, err
		}
		out = append(out, uint32(n))
	}
	return out, nil
}

// MustOID parses a constant OID.
func MustOID(s string) OID {
	o, err := ParseOID(s)
	if err != nil {
		panic(err)
	}
	return o
}

func (o OID) String() string {
	var b strings.Builder
	for i, n := range o {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strconv.FormatUint(uint64(n), 10))
	}
	return b.String()
}

// Dotted is the form gosnmp uses, with a leading dot.
func (o OID) Dotted() string { return "." + o.String() }

// Compare orders OIDs lexicographically.
func Compare(a, b OID) int { return slices.Compare(a, b) }

// Append returns o followed by more arcs, as a new OID.
func (o OID) Append(arcs ...uint32) OID {
	out := make(OID, 0, len(o)+len(arcs))
	return append(append(out, o...), arcs...)
}

// HasPrefix reports whether o starts with p.
func (o OID) HasPrefix(p OID) bool { return len(o) >= len(p) && slices.Equal(o[:len(p)], p) }

// Well-known OIDs.
var (
	OIDSystem      = MustOID("1.3.6.1.2.1.1")
	OIDSysUpTime   = MustOID("1.3.6.1.2.1.1.3.0")
	OIDSnmpTrapOID = MustOID("1.3.6.1.6.3.1.1.4.1.0")
	// OIDEntPhysicalEntry is ENTITY-MIB entPhysicalEntry (RFC 6933).
	OIDEntPhysicalEntry = MustOID("1.3.6.1.2.1.47.1.1.1.1")
	// OIDEntPhySensorEntry is ENTITY-SENSOR-MIB entPhySensorEntry
	// (RFC 3433).
	OIDEntPhySensorEntry = MustOID("1.3.6.1.2.1.99.1.1.1")
	// OIDEnterprise is the company's private enterprise number.
	OIDEnterprise = MustOID("1.3.6.1.4.1.67518")
	// OIDDcEmsMIB is SEMITRONICA-DC-EMS-MIB. Arc 1 of the enterprise
	// belongs to SEMITRONICA-ION-MIB (ion-snmp).
	OIDDcEmsMIB           = OIDEnterprise.Append(2)
	OIDDcEmsNotifications = OIDDcEmsMIB.Append(0)
	OIDDcEmsObjects       = OIDDcEmsMIB.Append(1)
	OIDDcEmsSite          = OIDDcEmsObjects.Append(1)
	OIDDcEmsPointEntry    = OIDDcEmsObjects.Append(2, 1)
	OIDDcEmsAlarmEntry    = OIDDcEmsObjects.Append(3, 1)
	OIDDcEmsProduct       = OIDDcEmsMIB.Append(3, 1)
)

// Notification OIDs of SEMITRONICA-DC-EMS-MIB.
var (
	OIDTrapAlarmRaised       = OIDDcEmsNotifications.Append(1)
	OIDTrapAlarmCleared      = OIDDcEmsNotifications.Append(2)
	OIDTrapAlarmAcknowledged = OIDDcEmsNotifications.Append(3)
	OIDTrapAlarmActive       = OIDDcEmsNotifications.Append(4)
	OIDTrapTest              = OIDDcEmsNotifications.Append(5)
)
