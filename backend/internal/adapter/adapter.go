// Package adapter defines the interface every device driver implements.
//
// An adapter owns the connection to one device. The collector calls it
// from a single goroutine, so an adapter needs no locking of its own: polls
// and commands never overlap. A failing adapter only affects its own device.
package adapter

import (
	"context"
	"errors"

	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// Command is a request to a device.
type Command struct {
	Action  string      `json:"action"`
	Channel int         `json:"channel,omitempty"`
	Group   int         `json:"group,omitempty"`
	Sector  int         `json:"sector,omitempty"`
	Point   string      `json:"point,omitempty"`
	Value   model.Value `json:"value"`
}

// Expectation is a point whose value confirms a command took effect when
// it equals any of AnyOf.
type Expectation struct {
	Key   model.PointKey
	AnyOf []model.Value
}

// Met reports whether a value satisfies the expectation.
func (e Expectation) Met(v model.Value) bool {
	for _, w := range e.AnyOf {
		if v.Equal(w) {
			return true
		}
	}
	return false
}

// Result is the outcome of a command the device accepted.
type Result struct {
	Message string
	// Expect lists values the next polls must show; the command service
	// waits for them before it reports success.
	Expect []Expectation
}

// Action describes a command a device supports.
type Action struct {
	Name string `json:"name"`
	// MinRole is the lowest role allowed to use it: operator or
	// maintenance.
	MinRole     string `json:"minRole"`
	Description string `json:"description"`
}

// Adapter is a device driver.
type Adapter interface {
	// Points describes the points the device publishes.
	Points() []model.PointMeta
	// Actions lists the commands the device supports.
	Actions() []Action
	// Connect opens the connection. The collector calls it before the
	// first poll and again after failures, with back-off.
	Connect(ctx context.Context) error
	// Poll reads the device once.
	Poll(ctx context.Context) ([]model.Sample, error)
	// Execute carries out a command.
	Execute(ctx context.Context, c Command) (Result, error)
	// Close releases the connection.
	Close() error
}

// Discoverer is an adapter whose points are only known once it has
// connected, such as a SunSpec device listing its models. The collector
// passes a function that describes them.
type Discoverer interface {
	OnDiscover(describe func([]model.PointMeta))
}

// ErrUnsupported is returned for a command the device does not have.
var ErrUnsupported = errors.New("the device does not support this command")

// RejectedError means the device refused a command.
type RejectedError struct{ Reason string }

func (e *RejectedError) Error() string { return "the device refused the command: " + e.Reason }

// InvalidError means the command's parameters are wrong.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }
