package ionlan

import (
	"errors"
	"fmt"
)

// Errors a device can answer with.
var (
	// ErrUnauthorized: the device wants the passcode, or refused it.
	ErrUnauthorized = errors.New("the device refused the request: wrong or missing passcode")
	// ErrBusy: the device is busy with another request. The client
	// retries before returning it.
	ErrBusy = errors.New("the device is busy with another request")
	// ErrNoData: the device has no data for the request.
	ErrNoData = errors.New("the device has no data for this request")
	// ErrUnsupported: the firmware does not have the route.
	ErrUnsupported = errors.New("the device does not support this request; its firmware may be older")
)

// DeviceError is any other error answer.
type DeviceError struct {
	Status  int
	Code    string
	Message string
	Path    string
}

func (e *DeviceError) Error() string {
	switch {
	case e.Message != "":
		return fmt.Sprintf("%s: the device answered %d: %s", e.Path, e.Status, e.Message)
	case e.Code != "":
		return fmt.Sprintf("%s: the device answered %d (%s)", e.Path, e.Status, e.Code)
	}
	return fmt.Sprintf("%s: the device answered HTTP %d", e.Path, e.Status)
}

// ConflictError is the 409 the firmware sends when a command asks two
// channels of one group for opposite states, or a mode the group cannot
// take now.
type ConflictError struct{ Reason string }

func (e *ConflictError) Error() string { return "the device refused the command: " + e.Reason }

// DecodeError means the answer did not have the expected shape.
type DecodeError struct{ What string }

func (e *DecodeError) Error() string { return "unexpected answer from the device: " + e.What }
