// Package ocpp is dc-ems's OCPP 1.6J central system, built on
// github.com/lorenzodonini/ocpp-go (MIT License), and the driver of the
// charge points that connect to it (driver ocpp).
//
// The stations connect to dc-ems, not the other way round: each one at
// ws://<ocpp.listen>/ocpp/<station_id> (wss:// with ocpp.tls), with HTTP
// basic authentication when it has a password. Only configured stations
// are let in. On connecting, a station is set to send its meter values
// every ocpp.meter_interval and asked for its status and meter values.
// Transaction ids are dc-ems's, kept in the database with each
// connector's running transaction, so a restart can still stop it.
package ocpp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	ocpp16 "github.com/lorenzodonini/ocpp-go/ocpp1.6"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/firmware"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/remotetrigger"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
)

// CentralSystem accepts the stations' connections.
type CentralSystem struct {
	cfg      *config.OCPP
	srv      *wsServer
	cs       ocpp16.CentralSystem
	db       *db.DB
	log      *slog.Logger
	now      func() time.Time
	stations map[string]*Station
	txMu     sync.Mutex
	started  atomic.Bool
	stopOnce sync.Once
}

// New returns the central system of a configuration, or nil without one.
func New(cfg *config.Config, d *db.DB, log *slog.Logger) *CentralSystem {
	if cfg.OCPP == nil {
		return nil
	}
	c := &CentralSystem{cfg: cfg.OCPP, db: d, log: log, now: time.Now, stations: map[string]*Station{}}
	c.srv = newWSServer(cfg.OCPP.Path, c.admit, log)
	c.cs = ocpp16.NewCentralSystem(nil, c.srv)
	c.cs.SetCoreHandler(&coreHandler{c})
	c.cs.SetFirmwareManagementHandler(&firmwareHandler{c})
	c.cs.SetNewChargePointHandler(func(cp ocpp16.ChargePointConnection) { c.connected(cp.ID(), cp.RemoteAddr()) })
	c.cs.SetChargePointDisconnectedHandler(func(cp ocpp16.ChargePointConnection) { c.disconnected(cp.ID()) })
	for i := range cfg.Devices {
		dev := &cfg.Devices[i]
		if dev.Driver != config.DriverOCPP || dev.Disabled || dev.OCPP == nil {
			continue
		}
		st := newStation(c, dev, cfg.Secret(dev.OCPP.PasswordSecret))
		c.stations[st.id] = st
	}
	return c
}

// Station returns the station of a device.
func (c *CentralSystem) Station(dev *config.Device) (*Station, error) {
	if c == nil || dev.OCPP == nil {
		return nil, fmt.Errorf("driver ocpp needs the ocpp section")
	}
	st, ok := c.stations[dev.OCPP.StationID]
	if !ok {
		return nil, fmt.Errorf("station %s is not configured", dev.OCPP.StationID)
	}
	return st, nil
}

// Start serves the stations on the listeners.
func (c *CentralSystem) Start(lns []net.Listener) {
	c.srv.serveOn(lns)
	for _, st := range c.stations {
		st.restore()
	}
	c.started.Store(true)
	go c.cs.Start(0, c.cfg.Path)
}

// Stop disconnects the stations and stops listening.
func (c *CentralSystem) Stop() {
	if !c.started.Load() {
		return
	}
	c.stopOnce.Do(func() { c.cs.Stop() })
}

// admit lets in a configured station with the right password.
func (c *CentralSystem) admit(id string, r *http.Request) int {
	st, ok := c.stations[id]
	if !ok {
		c.log.Warn("ocpp connection refused: unknown station", "station", id, "remote", r.RemoteAddr)
		return http.StatusNotFound
	}
	if st.password == "" {
		return 0
	}
	user, pass, ok := r.BasicAuth()
	if !ok || user != id || subtle.ConstantTimeCompare([]byte(pass), []byte(st.password)) != 1 {
		c.log.Warn("ocpp connection refused: wrong credentials", "station", id, "remote", r.RemoteAddr)
		return http.StatusUnauthorized
	}
	return 0
}

func (c *CentralSystem) connected(id string, remote net.Addr) {
	st := c.stations[id]
	if st == nil {
		return
	}
	st.setOnline(true, remote.String())
	go func() {
		// Let ocpp-go finish registering the connection.
		time.Sleep(500 * time.Millisecond)
		c.configure(st)
	}()
}

func (c *CentralSystem) disconnected(id string) {
	if st := c.stations[id]; st != nil {
		st.setOnline(false, "")
	}
}

// configure sets the meter value interval and measurands, and asks for
// the status and meter values of every connector.
func (c *CentralSystem) configure(st *Station) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if m := c.cfg.MeterInterval.D(); m > 0 {
		if err := c.ChangeConfiguration(ctx, st.id, "MeterValueSampleInterval", strconv.Itoa(int(m.Seconds()))); err != nil {
			c.log.Warn("ocpp station did not take the meter interval", "station", st.id, "err", err)
		}
	}
	if st.oc.Measurands != "" {
		if err := c.ChangeConfiguration(ctx, st.id, "MeterValuesSampledData", st.oc.Measurands); err != nil {
			c.log.Warn("ocpp station did not take the measurands", "station", st.id, "err", err)
		}
	}
	for n := 0; n <= st.oc.Connectors; n++ {
		_ = c.Trigger(ctx, st.id, "StatusNotification", n)
		if n > 0 {
			_ = c.Trigger(ctx, st.id, "MeterValues", n)
		}
	}
}

// nextTx returns a new transaction id.
func (c *CentralSystem) nextTx() int {
	c.txMu.Lock()
	defer c.txMu.Unlock()
	ctx := context.Background()
	n := 0
	if v, ok, err := c.db.GetKV(ctx, "ocpp.next_tx"); err == nil && ok {
		n, _ = strconv.Atoi(v)
	}
	if n < 1 {
		// Unique across a lost database too: start from the time.
		n = int(c.now().Unix() % 1_000_000_000)
	}
	_ = c.db.SetKV(ctx, "ocpp.next_tx", strconv.Itoa(n+1))
	return n
}

func (c *CentralSystem) saveKV(k string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = c.db.SetKV(context.Background(), k, string(b))
	}
	if err != nil {
		c.log.Warn("ocpp state not saved", "key", k, "err", err)
	}
}

// wait turns ocpp-go's callback into a result, within ctx.
func wait[T any](ctx context.Context, send func(cb func(T, error)) error) (T, error) {
	type res struct {
		v   T
		err error
	}
	ch := make(chan res, 1)
	var zero T
	if err := send(func(v T, err error) { ch <- res{v, err} }); err != nil {
		return zero, err
	}
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return zero, fmt.Errorf("no answer from the station: %w", ctx.Err())
	}
}

func refused(what string, status any) error {
	return &adapter.RejectedError{Reason: fmt.Sprintf("the station answered %s to %s", status, what)}
}

// RemoteStart asks the station to start a transaction on a connector.
func (c *CentralSystem) RemoteStart(ctx context.Context, id string, connector int, idTag string) error {
	conf, err := wait(ctx, func(cb func(*core.RemoteStartTransactionConfirmation, error)) error {
		return c.cs.RemoteStartTransaction(id, cb, idTag, func(r *core.RemoteStartTransactionRequest) { r.ConnectorId = &connector })
	})
	if err != nil {
		return err
	}
	if conf.Status != types.RemoteStartStopStatusAccepted {
		return refused("the remote start", conf.Status)
	}
	return nil
}

// RemoteStop asks the station to end a transaction.
func (c *CentralSystem) RemoteStop(ctx context.Context, id string, tx int) error {
	conf, err := wait(ctx, func(cb func(*core.RemoteStopTransactionConfirmation, error)) error {
		return c.cs.RemoteStopTransaction(id, cb, tx)
	})
	if err != nil {
		return err
	}
	if conf.Status != types.RemoteStartStopStatusAccepted {
		return refused("the remote stop", conf.Status)
	}
	return nil
}

// SetLimit sets a connector's TxDefaultProfile to one limit, as evcc does:
// absolute, starting a minute ago, stack level 0.
func (c *CentralSystem) SetLimit(ctx context.Context, id string, connector, profileID int, unit types.ChargingRateUnitType, limit float64) error {
	p := types.NewChargingProfile(profileID, 0, types.ChargingProfilePurposeTxDefaultProfile, types.ChargingProfileKindAbsolute,
		types.NewChargingSchedule(unit, types.NewChargingSchedulePeriod(0, limit)))
	p.ChargingSchedule.StartSchedule = types.NewDateTime(c.now().Add(-time.Minute))
	conf, err := wait(ctx, func(cb func(*smartcharging.SetChargingProfileConfirmation, error)) error {
		return c.cs.SetChargingProfile(id, cb, connector, p)
	})
	if err != nil {
		return err
	}
	if conf.Status != smartcharging.ChargingProfileStatusAccepted {
		return refused("the charging profile", conf.Status)
	}
	return nil
}

// Availability makes a connector (0: the station) operative or not.
func (c *CentralSystem) Availability(ctx context.Context, id string, connector int, operative bool) (string, error) {
	t := core.AvailabilityTypeInoperative
	if operative {
		t = core.AvailabilityTypeOperative
	}
	conf, err := wait(ctx, func(cb func(*core.ChangeAvailabilityConfirmation, error)) error {
		return c.cs.ChangeAvailability(id, cb, connector, t)
	})
	if err != nil {
		return "", err
	}
	switch conf.Status {
	case core.AvailabilityStatusAccepted:
		return "the station changed its availability", nil
	case core.AvailabilityStatusScheduled:
		return "the station changes its availability when the transaction ends", nil
	}
	return "", refused("the availability change", conf.Status)
}

// Reset restarts the station.
func (c *CentralSystem) Reset(ctx context.Context, id string, hard bool) error {
	t := core.ResetTypeSoft
	if hard {
		t = core.ResetTypeHard
	}
	conf, err := wait(ctx, func(cb func(*core.ResetConfirmation, error)) error { return c.cs.Reset(id, cb, t) })
	if err != nil {
		return err
	}
	if conf.Status != core.ResetStatusAccepted {
		return refused("the reset", conf.Status)
	}
	return nil
}

// Unlock releases a connector's cable.
func (c *CentralSystem) Unlock(ctx context.Context, id string, connector int) error {
	conf, err := wait(ctx, func(cb func(*core.UnlockConnectorConfirmation, error)) error {
		return c.cs.UnlockConnector(id, cb, connector)
	})
	if err != nil {
		return err
	}
	if conf.Status != core.UnlockStatusUnlocked {
		return refused("the unlock", conf.Status)
	}
	return nil
}

// Trigger asks the station to send a message now; connector 0 is the
// station.
func (c *CentralSystem) Trigger(ctx context.Context, id, message string, connector int) error {
	conf, err := wait(ctx, func(cb func(*remotetrigger.TriggerMessageConfirmation, error)) error {
		return c.cs.TriggerMessage(id, cb, remotetrigger.MessageTrigger(message), func(r *remotetrigger.TriggerMessageRequest) {
			if connector > 0 {
				r.ConnectorId = &connector
			}
		})
	})
	if err != nil {
		return err
	}
	if conf.Status != remotetrigger.TriggerMessageStatusAccepted {
		return refused("the trigger", conf.Status)
	}
	return nil
}

// ChangeConfiguration sets one of the station's configuration keys.
func (c *CentralSystem) ChangeConfiguration(ctx context.Context, id, key, value string) error {
	conf, err := wait(ctx, func(cb func(*core.ChangeConfigurationConfirmation, error)) error {
		return c.cs.ChangeConfiguration(id, cb, key, value)
	})
	if err != nil {
		return err
	}
	if conf.Status != core.ConfigurationStatusAccepted && conf.Status != core.ConfigurationStatusRebootRequired {
		return refused(key, conf.Status)
	}
	return nil
}

// coreHandler answers the Core profile's messages.
type coreHandler struct{ c *CentralSystem }

func (h *coreHandler) station(id string) (*Station, error) {
	st := h.c.stations[id]
	if st == nil {
		return nil, fmt.Errorf("unknown station %s", id)
	}
	st.seen()
	return st, nil
}

func idTagInfo(ok bool) *types.IdTagInfo {
	if ok {
		return types.NewIdTagInfo(types.AuthorizationStatusAccepted)
	}
	return types.NewIdTagInfo(types.AuthorizationStatusInvalid)
}

func (h *coreHandler) OnAuthorize(id string, r *core.AuthorizeRequest) (*core.AuthorizeConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	return core.NewAuthorizationConfirmation(idTagInfo(st.authorized(r.IdTag))), nil
}

func (h *coreHandler) OnBootNotification(id string, r *core.BootNotificationRequest) (*core.BootNotificationConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	st.boot(r)
	h.c.log.Info("ocpp station booted", "station", id, "vendor", r.ChargePointVendor, "model", r.ChargePointModel, "firmware", r.FirmwareVersion)
	go func() {
		time.Sleep(time.Second)
		h.c.configure(st)
	}()
	return core.NewBootNotificationConfirmation(types.NewDateTime(h.c.now()), int(h.c.cfg.Heartbeat.D().Seconds()),
		core.RegistrationStatusAccepted), nil
}

func (h *coreHandler) OnDataTransfer(id string, _ *core.DataTransferRequest) (*core.DataTransferConfirmation, error) {
	if _, err := h.station(id); err != nil {
		return nil, err
	}
	return core.NewDataTransferConfirmation(core.DataTransferStatusUnknownVendorId), nil
}

func (h *coreHandler) OnHeartbeat(id string, _ *core.HeartbeatRequest) (*core.HeartbeatConfirmation, error) {
	if _, err := h.station(id); err != nil {
		return nil, err
	}
	return core.NewHeartbeatConfirmation(types.NewDateTime(h.c.now())), nil
}

func (h *coreHandler) OnMeterValues(id string, r *core.MeterValuesRequest) (*core.MeterValuesConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	st.meterValues(r.ConnectorId, r.MeterValue)
	return core.NewMeterValuesConfirmation(), nil
}

func (h *coreHandler) OnStatusNotification(id string, r *core.StatusNotificationRequest) (*core.StatusNotificationConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	st.status(r)
	return core.NewStatusNotificationConfirmation(), nil
}

func (h *coreHandler) OnStartTransaction(id string, r *core.StartTransactionRequest) (*core.StartTransactionConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	tx := h.c.nextTx()
	ok := st.startTx(r, tx)
	return core.NewStartTransactionConfirmation(idTagInfo(ok), tx), nil
}

func (h *coreHandler) OnStopTransaction(id string, r *core.StopTransactionRequest) (*core.StopTransactionConfirmation, error) {
	st, err := h.station(id)
	if err != nil {
		return nil, err
	}
	st.stopTx(r)
	conf := core.NewStopTransactionConfirmation()
	if r.IdTag != "" {
		conf.IdTagInfo = idTagInfo(true)
	}
	return conf, nil
}

// firmwareHandler acknowledges the FirmwareManagement profile's
// notifications.
type firmwareHandler struct{ c *CentralSystem }

func (h *firmwareHandler) OnDiagnosticsStatusNotification(id string, r *firmware.DiagnosticsStatusNotificationRequest) (*firmware.DiagnosticsStatusNotificationConfirmation, error) {
	if st := h.c.stations[id]; st != nil {
		st.seen()
		h.c.log.Info("ocpp diagnostics status", "station", id, "status", r.Status)
	}
	return firmware.NewDiagnosticsStatusNotificationConfirmation(), nil
}

func (h *firmwareHandler) OnFirmwareStatusNotification(id string, r *firmware.FirmwareStatusNotificationRequest) (*firmware.FirmwareStatusNotificationConfirmation, error) {
	if st := h.c.stations[id]; st != nil {
		st.seen()
		st.mu.Lock()
		st.fwStatus = strings.TrimSpace(string(r.Status))
		st.mu.Unlock()
	}
	return firmware.NewFirmwareStatusNotificationConfirmation(), nil
}
