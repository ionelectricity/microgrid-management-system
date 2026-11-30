// Package model defines the normalised data model shared by every part of
// dc-ems: point keys, typed values, quality flags and samples.
//
// A point is one measured or derived quantity, such as the voltage of a
// relay channel or the dew point of a cold aisle. Every value carries the
// time it was measured and a quality flag, so that a stale or simulated value
// can never pass for a fresh measurement.
package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Quality tells how far a value can be trusted.
type Quality uint8

const (
	// QualityGood is a fresh value read from a device in the last poll.
	QualityGood Quality = iota
	// QualityStale is the last good value of a device that has stopped
	// answering. It is kept for display, but must not drive decisions.
	QualityStale
	// QualityBad is a value the device reported as invalid, or that could
	// not be decoded.
	QualityBad
	// QualitySimulated comes from the simulator adapter, never from
	// hardware. User interfaces must say so.
	QualitySimulated
)

var qualityNames = [...]string{"good", "stale", "bad", "simulated"}

func (q Quality) String() string {
	if int(q) < len(qualityNames) {
		return qualityNames[q]
	}
	return "q" + strconv.Itoa(int(q))
}

// ParseQuality is the inverse of Quality.String.
func ParseQuality(s string) (Quality, error) {
	for i, n := range qualityNames {
		if n == s {
			return Quality(i), nil
		}
	}
	return 0, fmt.Errorf("unknown quality %q", s)
}

// MarshalText implements encoding.TextMarshaler.
func (q Quality) MarshalText() ([]byte, error) { return []byte(q.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (q *Quality) UnmarshalText(b []byte) error {
	v, err := ParseQuality(string(b))
	if err != nil {
		return err
	}
	*q = v
	return nil
}

// Usable reports whether a value of this quality may drive control or alarm
// decisions. Stale and bad values may not.
func (q Quality) Usable() bool { return q == QualityGood || q == QualitySimulated }

// Kind is the type of a value.
type Kind uint8

const (
	KindNumber Kind = iota
	KindBool
	KindString
)

func (k Kind) String() string {
	switch k {
	case KindNumber:
		return "number"
	case KindBool:
		return "bool"
	case KindString:
		return "string"
	}
	return "kind" + strconv.Itoa(int(k))
}

// MarshalText implements encoding.TextMarshaler.
func (k Kind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// Value is a number, a boolean or a short string. The zero value is the
// number 0.
type Value struct {
	kind Kind
	num  float64
	str  string
}

// Number returns a numeric value.
func Number(f float64) Value { return Value{kind: KindNumber, num: f} }

// Bool returns a boolean value.
func Bool(b bool) Value {
	if b {
		return Value{kind: KindBool, num: 1}
	}
	return Value{kind: KindBool}
}

// String returns a text value, used for enumerations such as a relay mode.
func String(s string) Value { return Value{kind: KindString, str: s} }

// Kind returns the type of v.
func (v Value) Kind() Kind { return v.kind }

// Float returns v as a number. A boolean is 1 or 0. A string has no number,
// and ok is false.
func (v Value) Float() (f float64, ok bool) {
	switch v.kind {
	case KindNumber, KindBool:
		return v.num, true
	}
	return 0, false
}

// IsTrue reports whether v is the boolean true or a non-zero number.
func (v Value) IsTrue() bool {
	switch v.kind {
	case KindNumber, KindBool:
		return v.num != 0
	}
	return false
}

// Text returns v as a string.
func (v Value) Text() string {
	switch v.kind {
	case KindBool:
		return strconv.FormatBool(v.num != 0)
	case KindString:
		return v.str
	}
	return strconv.FormatFloat(v.num, 'g', -1, 64)
}

// Equal reports whether two values have the same kind and content.
func (v Value) Equal(o Value) bool {
	if v.kind != o.kind {
		return false
	}
	if v.kind == KindString {
		return v.str == o.str
	}
	return v.num == o.num || (math.IsNaN(v.num) && math.IsNaN(o.num))
}

// MarshalJSON writes a number, a boolean or a string. NaN and infinities,
// which JSON cannot carry, are written as null.
func (v Value) MarshalJSON() ([]byte, error) {
	switch v.kind {
	case KindBool:
		if v.num != 0 {
			return []byte("true"), nil
		}
		return []byte("false"), nil
	case KindString:
		return json.Marshal(v.str)
	}
	if math.IsNaN(v.num) || math.IsInf(v.num, 0) {
		return []byte("null"), nil
	}
	return strconv.AppendFloat(nil, v.num, 'g', -1, 64), nil
}

// UnmarshalJSON reads a number, a boolean or a string. null reads as NaN.
func (v *Value) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch {
	case s == "null":
		*v = Number(math.NaN())
	case s == "true":
		*v = Bool(true)
	case s == "false":
		*v = Bool(false)
	case strings.HasPrefix(s, `"`):
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		*v = String(str)
	default:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return fmt.Errorf("value %s is not a number, boolean or string", s)
		}
		*v = Number(f)
	}
	return nil
}

// PointKey names a point as "<device>/<quantity>", for example
// "relay-s1/ch1.voltage" or "dc/bus.band".
type PointKey string

// Key joins a device id and a quantity into a point key.
func Key(device, quantity string) PointKey { return PointKey(device + "/" + quantity) }

// Split returns the device id and the quantity of k.
func (k PointKey) Split() (device, quantity string) {
	d, q, _ := strings.Cut(string(k), "/")
	return d, q
}

// Device returns the device id of k.
func (k PointKey) Device() string { d, _ := k.Split(); return d }

// Quantity returns the quantity of k.
func (k PointKey) Quantity() string { _, q := k.Split(); return q }

// ErrBadKey is returned by ParseKey.
var ErrBadKey = errors.New("a point key has the form <device>/<quantity>")

// ParseKey checks that s is a well-formed point key.
func ParseKey(s string) (PointKey, error) {
	d, q, ok := strings.Cut(s, "/")
	if !ok || !ValidID(d) || q == "" || strings.ContainsAny(q, "/ \t\n") {
		return "", fmt.Errorf("%q: %w", s, ErrBadKey)
	}
	return PointKey(s), nil
}

// ValidID reports whether s may be used as a device, zone, sector or rule
// id: 1 to 64 characters from a-z, 0-9, '-' and '_', starting with a letter
// or digit.
func ValidID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// Sample is one value of one point at one time.
type Sample struct {
	Key     PointKey
	Value   Value
	Time    time.Time
	Quality Quality
}

// PointMeta describes a point.
type PointMeta struct {
	Key      PointKey `json:"key"`
	Name     string   `json:"name,omitempty"`
	Unit     string   `json:"unit,omitempty"`
	Kind     Kind     `json:"kind"`
	Writable bool     `json:"writable,omitempty"`
	// Historize is false for points that must not be written to the
	// historian, such as text values.
	Historize bool `json:"-"`
}

// PointState is the live value of a point as clients see it. Times are Unix
// milliseconds, the convention for time series across the API.
type PointState struct {
	Key     PointKey `json:"key"`
	Value   Value    `json:"value"`
	Unit    string   `json:"unit,omitempty"`
	TS      int64    `json:"ts"`
	Quality Quality  `json:"quality"`
}

// UnixMilli converts a time to Unix milliseconds, with the zero time as 0.
func UnixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
