package sim

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	ocpp16 "github.com/lorenzodonini/ocpp-go/ocpp1.6"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/remotetrigger"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/lorenzodonini/ocpp-go/ws"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// The identity a simulated charge point boots with; the ocpp driver flags
// the values of a station that boots so as simulated.
const (
	ChargePointVendor = "dc-ems"
	ChargePointModel  = "simulator"
)

// Vehicle incidents of the chargepoint profile.
var chargePointIncidents = []string{"plug_in", "unplug", "swipe_card", "fault", "clear_fault"}

// ChargePoint is a simulated OCPP 1.6J charge point, connector 1 of an
// ocpp station: it connects to dc-ems's own central system as the
// station, so the whole OCPP path runs without hardware. A vehicle (60
// kWh, 16 A on three phases) plugs in 20 seconds after the start, waits
// for a remote start or a card, charges within the limit it is given up
// to 80 %, and stays plugged in until unplugged.
type ChargePoint struct {
	id      string
	url     string
	station string
	pass    string
	tls     bool
	conns   int
	now     func() time.Time

	mu        sync.Mutex
	cp        ocpp16.ChargePoint
	online    bool
	started   time.Time
	status    core.ChargePointStatus
	errCode   core.ChargePointErrorCode
	plugged   bool
	autoPlug  bool
	authed    bool // remote start accepted before the plug-in
	tx        int
	limitA    float64
	energyWh  float64
	soc       float64
	interval  time.Duration
	lastMeter time.Time
	lastStep  time.Time
	stop      chan struct{}
	loopDone  chan struct{}
}

// NewChargePoint returns the simulated charge point of a device whose
// simulator.station names an ocpp device.
func NewChargePoint(d *config.Device, cfg *config.Config) (*ChargePoint, error) {
	st := cfg.Device(d.Simulator.Station)
	if st == nil || st.OCPP == nil || cfg.OCPP == nil || len(cfg.OCPP.Listen) == 0 {
		return nil, fmt.Errorf("simulator.station must name an ocpp device, with the ocpp section")
	}
	host, port, err := net.SplitHostPort(cfg.OCPP.Listen[0])
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "ws"
	if cfg.OCPP.TLS {
		scheme = "wss"
	}
	return &ChargePoint{id: d.ID, url: scheme + "://" + net.JoinHostPort(host, port) + cfg.OCPP.Path[:len(cfg.OCPP.Path)-1],
		station: st.OCPP.StationID, pass: cfg.Secret(st.OCPP.PasswordSecret), tls: cfg.OCPP.TLS, conns: st.OCPP.Connectors,
		now: time.Now, status: core.ChargePointStatusAvailable, errCode: core.NoError, autoPlug: true, limitA: 16, soc: 30,
		interval: 10 * time.Second}, nil
}

func (c *ChargePoint) key(q string) model.PointKey { return model.Key(c.id, q) }

// Points implements adapter.Adapter.
func (c *ChargePoint) Points() []model.PointMeta {
	return []model.PointMeta{
		{Key: c.key("vehicle_soc"), Name: "Simulated vehicle state of charge", Unit: "%", Kind: model.KindNumber, Historize: true},
		{Key: c.key("plugged"), Name: "Simulated vehicle plugged in", Kind: model.KindBool, Historize: true},
		{Key: c.key("connected"), Name: "Connected to the central system", Kind: model.KindBool, Historize: true},
	}
}

// Actions implements adapter.Adapter.
func (c *ChargePoint) Actions() []adapter.Action {
	return []adapter.Action{{Name: ActionInject, MinRole: "maintenance", Description: "Act out the vehicle or the station: " + strings.Join(chargePointIncidents, ", ") + "."}}
}

// Connect connects to the central system, as the station.
func (c *ChargePoint) Connect(context.Context) error {
	c.mu.Lock()
	if c.online {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	var client *ws.Client
	if c.tls {
		client = ws.NewTLSClient(&tls.Config{InsecureSkipVerify: true}) //nolint:gosec // a simulator on the loopback
	} else {
		client = ws.NewClient()
	}
	if c.pass != "" {
		client.SetBasicAuth(c.station, c.pass)
	}
	cp := ocpp16.NewChargePoint(c.station, nil, client)
	h := &cpHandler{c: c}
	cp.SetCoreHandler(h)
	cp.SetSmartChargingHandler(h)
	cp.SetRemoteTriggerHandler(h)
	if err := cp.Start(c.url); err != nil {
		return fmt.Errorf("the simulated charge point cannot reach %s: %w", c.url, err)
	}
	if _, err := cp.BootNotification(ChargePointModel, ChargePointVendor, func(r *core.BootNotificationRequest) {
		r.FirmwareVersion = "sim-1"
		r.ChargePointSerialNumber = c.id
	}); err != nil {
		cp.Stop()
		return err
	}
	c.mu.Lock()
	c.cp, c.online = cp, true
	if c.started.IsZero() {
		c.started = c.now()
	}
	c.stop, c.loopDone = make(chan struct{}), make(chan struct{})
	stop, done := c.stop, c.loopDone
	c.mu.Unlock()
	for n := 0; n <= c.conns; n++ {
		c.sendStatus(n)
	}
	go c.loop(stop, done)
	return nil
}

// loop runs the vehicle and sends the meter values.
func (c *ChargePoint) loop(stop, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			c.step()
		}
	}
}

func (c *ChargePoint) step() {
	now := c.now()
	c.mu.Lock()
	dt := now.Sub(c.lastStep)
	if c.lastStep.IsZero() || dt > 5*time.Second {
		dt = time.Second
	}
	c.lastStep = now
	plugNow := c.autoPlug && !c.plugged && now.Sub(c.started) >= 20*time.Second
	if plugNow {
		c.autoPlug = false
	}
	charging := c.status == core.ChargePointStatusCharging
	if charging {
		kw := c.powerKW()
		c.energyWh += kw * 1000 * dt.Hours()
		c.soc = math.Min(100, c.soc+kw*dt.Hours()/60*100)
		if c.soc >= 80 {
			c.status = core.ChargePointStatusSuspendedEV
		}
	}
	meterDue := now.Sub(c.lastMeter) >= c.interval
	if meterDue {
		c.lastMeter = now
	}
	status := c.status
	c.mu.Unlock()
	if plugNow {
		c.plugIn()
	}
	if status != core.ChargePointStatusCharging && charging {
		c.sendStatus(1)
	}
	if meterDue {
		c.sendMeterValues()
	}
}

// powerKW is what the vehicle draws within the limit. The caller holds mu.
func (c *ChargePoint) powerKW() float64 {
	if c.status != core.ChargePointStatusCharging || c.limitA < 6 {
		return 0
	}
	return math.Min(c.limitA, 16) * 230 * 3 / 1000
}

func (c *ChargePoint) plugIn() {
	c.mu.Lock()
	if c.plugged || c.errCode != core.NoError {
		c.mu.Unlock()
		return
	}
	c.plugged, c.status = true, core.ChargePointStatusPreparing
	authed := c.authed
	c.mu.Unlock()
	c.sendStatus(1)
	if authed {
		go c.startTx("dc-ems")
	}
}

func (c *ChargePoint) startTx(tag string) {
	c.mu.Lock()
	cp := c.cp
	if cp == nil || c.tx != 0 || !c.plugged {
		c.mu.Unlock()
		return
	}
	meter := int(c.energyWh)
	c.mu.Unlock()
	conf, err := cp.StartTransaction(1, tag, meter, types.NewDateTime(c.now()))
	if err != nil || conf.IdTagInfo == nil || conf.IdTagInfo.Status != types.AuthorizationStatusAccepted {
		return
	}
	c.mu.Lock()
	c.tx, c.authed = conf.TransactionId, false
	c.status = core.ChargePointStatusCharging
	if c.limitA < 6 {
		c.status = core.ChargePointStatusSuspendedEVSE
	}
	c.mu.Unlock()
	c.sendStatus(1)
	c.sendMeterValues()
}

func (c *ChargePoint) stopTx(reason core.Reason) {
	c.mu.Lock()
	cp, tx := c.cp, c.tx
	if cp == nil || tx == 0 {
		c.mu.Unlock()
		return
	}
	c.tx = 0
	meter := int(c.energyWh)
	c.status = core.ChargePointStatusFinishing
	if !c.plugged {
		c.status = core.ChargePointStatusAvailable
	}
	c.mu.Unlock()
	_, _ = cp.StopTransaction(meter, types.NewDateTime(c.now()), tx, func(r *core.StopTransactionRequest) { r.Reason = reason })
	c.sendStatus(1)
}

func (c *ChargePoint) sendStatus(n int) {
	c.mu.Lock()
	cp := c.cp
	status, code := c.status, c.errCode
	if n != 1 {
		status, code = core.ChargePointStatusAvailable, core.NoError
	}
	c.mu.Unlock()
	if cp != nil {
		_, _ = cp.StatusNotification(n, code, status)
	}
}

func (c *ChargePoint) sendMeterValues() {
	c.mu.Lock()
	cp := c.cp
	kw := c.powerKW()
	e, soc, plugged := c.energyWh, c.soc, c.plugged
	c.mu.Unlock()
	if cp == nil {
		return
	}
	amps := kw * 1000 / (230 * 3)
	f := func(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }
	sv := []types.SampledValue{
		{Measurand: types.MeasurandEnergyActiveImportRegister, Unit: types.UnitOfMeasureWh, Value: f(e)},
		{Measurand: types.MeasurandPowerActiveImport, Unit: types.UnitOfMeasureW, Value: f(kw * 1000)},
	}
	for _, ph := range []types.Phase{types.PhaseL1, types.PhaseL2, types.PhaseL3} {
		sv = append(sv, types.SampledValue{Measurand: types.MeasurandCurrentImport, Phase: ph, Unit: types.UnitOfMeasureA, Value: f(amps)})
	}
	for _, ph := range []types.Phase{types.PhaseL1N, types.PhaseL2N, types.PhaseL3N} {
		sv = append(sv, types.SampledValue{Measurand: types.MeasurandVoltage, Phase: ph, Unit: types.UnitOfMeasureV, Value: "230"})
	}
	if plugged {
		sv = append(sv, types.SampledValue{Measurand: types.MeasurandSoC, Unit: types.UnitOfMeasurePercent, Value: f(soc)})
	}
	_, _ = cp.MeterValues(1, []types.MeterValue{{Timestamp: types.NewDateTime(c.now()), SampledValue: sv}})
}

// Poll implements adapter.Adapter.
func (c *ChargePoint) Poll(context.Context) ([]model.Sample, error) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online {
		return nil, errors.New("the simulated charge point is not connected")
	}
	s := func(q string, v model.Value) model.Sample {
		return model.Sample{Key: c.key(q), Value: v, Time: now, Quality: model.QualitySimulated}
	}
	return []model.Sample{s("vehicle_soc", model.Number(round(c.soc, 1))), s("plugged", model.Bool(c.plugged)),
		s("connected", model.Bool(c.online))}, nil
}

// Execute acts out the vehicle or the station.
func (c *ChargePoint) Execute(_ context.Context, cmd adapter.Command) (adapter.Result, error) {
	if cmd.Action != ActionInject {
		return adapter.Result{}, adapter.ErrUnsupported
	}
	switch cmd.Value.Text() {
	case "plug_in":
		c.mu.Lock()
		c.autoPlug = false
		c.mu.Unlock()
		c.plugIn()
	case "unplug":
		c.mu.Lock()
		c.plugged, c.autoPlug = false, false
		tx := c.tx
		if tx == 0 && c.errCode == core.NoError {
			c.status = core.ChargePointStatusAvailable
		}
		c.mu.Unlock()
		if tx != 0 {
			c.stopTx(core.ReasonEVDisconnected)
		} else {
			c.sendStatus(1)
		}
	case "swipe_card":
		go c.startTx("SIM-CARD-1")
	case "fault":
		c.mu.Lock()
		c.errCode, c.status = core.GroundFailure, core.ChargePointStatusFaulted
		c.mu.Unlock()
		c.stopTx(core.ReasonOther)
		c.mu.Lock()
		c.status = core.ChargePointStatusFaulted
		c.mu.Unlock()
		c.sendStatus(1)
	case "clear_fault":
		c.mu.Lock()
		c.errCode, c.status = core.NoError, core.ChargePointStatusAvailable
		if c.plugged {
			c.status = core.ChargePointStatusPreparing
		}
		c.mu.Unlock()
		c.sendStatus(1)
	default:
		return adapter.Result{}, &adapter.InvalidError{Reason: "use one of " + strings.Join(chargePointIncidents, ", ")}
	}
	return adapter.Result{Message: "simulated: " + cmd.Value.Text()}, nil
}

// Close disconnects from the central system.
func (c *ChargePoint) Close() error {
	c.mu.Lock()
	cp, stop, done := c.cp, c.stop, c.loopDone
	c.cp, c.online = nil, false
	c.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	if cp != nil {
		cp.Stop()
	}
	return nil
}

// cpHandler answers the central system's requests.
type cpHandler struct{ c *ChargePoint }

func (h *cpHandler) OnChangeAvailability(r *core.ChangeAvailabilityRequest) (*core.ChangeAvailabilityConfirmation, error) {
	c := h.c
	c.mu.Lock()
	busy := c.tx != 0
	if !busy && r.ConnectorId <= 1 {
		if r.Type == core.AvailabilityTypeInoperative {
			c.status = core.ChargePointStatusUnavailable
		} else if c.errCode == core.NoError {
			c.status = core.ChargePointStatusAvailable
			if c.plugged {
				c.status = core.ChargePointStatusPreparing
			}
		}
	}
	c.mu.Unlock()
	if busy {
		return core.NewChangeAvailabilityConfirmation(core.AvailabilityStatusScheduled), nil
	}
	go c.sendStatus(1)
	return core.NewChangeAvailabilityConfirmation(core.AvailabilityStatusAccepted), nil
}

func (h *cpHandler) OnChangeConfiguration(r *core.ChangeConfigurationRequest) (*core.ChangeConfigurationConfirmation, error) {
	if r.Key == "MeterValueSampleInterval" {
		if n, err := strconv.Atoi(r.Value); err == nil && n > 0 {
			h.c.mu.Lock()
			h.c.interval = time.Duration(n) * time.Second
			h.c.mu.Unlock()
		}
		return core.NewChangeConfigurationConfirmation(core.ConfigurationStatusAccepted), nil
	}
	return core.NewChangeConfigurationConfirmation(core.ConfigurationStatusNotSupported), nil
}

func (h *cpHandler) OnClearCache(*core.ClearCacheRequest) (*core.ClearCacheConfirmation, error) {
	return core.NewClearCacheConfirmation(core.ClearCacheStatusAccepted), nil
}

func (h *cpHandler) OnDataTransfer(*core.DataTransferRequest) (*core.DataTransferConfirmation, error) {
	return core.NewDataTransferConfirmation(core.DataTransferStatusUnknownVendorId), nil
}

func (h *cpHandler) OnGetConfiguration(*core.GetConfigurationRequest) (*core.GetConfigurationConfirmation, error) {
	return core.NewGetConfigurationConfirmation(nil), nil
}

func (h *cpHandler) OnRemoteStartTransaction(*core.RemoteStartTransactionRequest) (*core.RemoteStartTransactionConfirmation, error) {
	c := h.c
	c.mu.Lock()
	ok := c.tx == 0 && c.errCode == core.NoError && c.status != core.ChargePointStatusUnavailable
	plugged := c.plugged
	if ok && !plugged {
		c.authed = true
	}
	c.mu.Unlock()
	if !ok {
		return core.NewRemoteStartTransactionConfirmation(types.RemoteStartStopStatusRejected), nil
	}
	if plugged {
		go c.startTx("dc-ems")
	}
	return core.NewRemoteStartTransactionConfirmation(types.RemoteStartStopStatusAccepted), nil
}

func (h *cpHandler) OnRemoteStopTransaction(r *core.RemoteStopTransactionRequest) (*core.RemoteStopTransactionConfirmation, error) {
	c := h.c
	c.mu.Lock()
	ok := c.tx != 0 && c.tx == r.TransactionId
	c.mu.Unlock()
	if !ok {
		return core.NewRemoteStopTransactionConfirmation(types.RemoteStartStopStatusRejected), nil
	}
	go c.stopTx(core.ReasonRemote)
	return core.NewRemoteStopTransactionConfirmation(types.RemoteStartStopStatusAccepted), nil
}

func (h *cpHandler) OnReset(*core.ResetRequest) (*core.ResetConfirmation, error) {
	return core.NewResetConfirmation(core.ResetStatusRejected), nil
}

func (h *cpHandler) OnUnlockConnector(*core.UnlockConnectorRequest) (*core.UnlockConnectorConfirmation, error) {
	return core.NewUnlockConnectorConfirmation(core.UnlockStatusUnlocked), nil
}

func (h *cpHandler) OnSetChargingProfile(r *smartcharging.SetChargingProfileRequest) (*smartcharging.SetChargingProfileConfirmation, error) {
	p := r.ChargingProfile
	if p == nil || p.ChargingSchedule == nil || len(p.ChargingSchedule.ChargingSchedulePeriod) == 0 {
		return smartcharging.NewSetChargingProfileConfirmation(smartcharging.ChargingProfileStatusRejected), nil
	}
	limit := p.ChargingSchedule.ChargingSchedulePeriod[0].Limit
	if p.ChargingSchedule.ChargingRateUnit == types.ChargingRateUnitWatts {
		limit = limit / (230 * 3)
	}
	c := h.c
	c.mu.Lock()
	c.limitA = limit
	changed := false
	switch {
	case c.status == core.ChargePointStatusCharging && limit < 6:
		c.status, changed = core.ChargePointStatusSuspendedEVSE, true
	case c.status == core.ChargePointStatusSuspendedEVSE && limit >= 6 && c.tx != 0:
		c.status, changed = core.ChargePointStatusCharging, true
	}
	c.mu.Unlock()
	if changed {
		go c.sendStatus(1)
	}
	return smartcharging.NewSetChargingProfileConfirmation(smartcharging.ChargingProfileStatusAccepted), nil
}

func (h *cpHandler) OnClearChargingProfile(*smartcharging.ClearChargingProfileRequest) (*smartcharging.ClearChargingProfileConfirmation, error) {
	h.c.mu.Lock()
	h.c.limitA = 16
	h.c.mu.Unlock()
	return smartcharging.NewClearChargingProfileConfirmation(smartcharging.ClearChargingProfileStatusAccepted), nil
}

func (h *cpHandler) OnGetCompositeSchedule(*smartcharging.GetCompositeScheduleRequest) (*smartcharging.GetCompositeScheduleConfirmation, error) {
	return smartcharging.NewGetCompositeScheduleConfirmation(smartcharging.GetCompositeScheduleStatusRejected), nil
}

func (h *cpHandler) OnTriggerMessage(r *remotetrigger.TriggerMessageRequest) (*remotetrigger.TriggerMessageConfirmation, error) {
	c := h.c
	switch string(r.RequestedMessage) {
	case "StatusNotification":
		n := 0
		if r.ConnectorId != nil {
			n = *r.ConnectorId
		}
		go c.sendStatus(n)
	case "MeterValues":
		go c.sendMeterValues()
	case "Heartbeat":
		go func() {
			c.mu.Lock()
			cp := c.cp
			c.mu.Unlock()
			if cp != nil {
				_, _ = cp.Heartbeat()
			}
		}()
	default:
		return remotetrigger.NewTriggerMessageConfirmation(remotetrigger.TriggerMessageStatusNotImplemented), nil
	}
	return remotetrigger.NewTriggerMessageConfirmation(remotetrigger.TriggerMessageStatusAccepted), nil
}
