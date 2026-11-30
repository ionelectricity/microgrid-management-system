// Package drivers creates the adapter for a configured device.
package drivers

import (
	"fmt"
	"log/slog"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/evcc"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/ionrelay"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/mbmd"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/modbusdev"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/sim"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/snmpdev"
	"github.com/sampaio96/modsecur-ems/backend/internal/adapter/sunspec"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
)

// New returns the adapter for a device.
func New(cfg *config.Config, d *config.Device, log *slog.Logger) (adapter.Adapter, error) {
	switch d.Driver {
	case config.DriverIonLAN:
		return ionrelay.New(d, cfg)
	case config.DriverModbus:
		return modbusdev.New(d, log)
	case config.DriverSimulator:
		return sim.New(d), nil
	case config.DriverSNMP:
		return snmpdev.New(d, cfg)
	case config.DriverSunSpec:
		return sunspec.New(d, log)
	case config.DriverEVCC:
		return evcc.New(d, cfg)
	case config.DriverMbmd:
		return mbmd.New(d, log)
	}
	return nil, fmt.Errorf("unknown driver %q", d.Driver)
}
