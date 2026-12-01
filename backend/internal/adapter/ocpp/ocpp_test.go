package ocpp

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ocpp16 "github.com/lorenzodonini/ocpp-go/ocpp1.6"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/core"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/remotetrigger"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/smartcharging"
	"github.com/lorenzodonini/ocpp-go/ocpp1.6/types"
	"github.com/lorenzodonini/ocpp-go/ws"

	"github.com/sampaio96/modsecur-ems/backend/internal/adapter"
	"github.com/sampaio96/modsecur-ems/backend/internal/config"
	"github.com/sampaio96/modsecur-ems/backend/internal/db"
	"github.com/sampaio96/modsecur-ems/backend/internal/model"
)

// cpHandler is the test charge point: it accepts everything and records
// what the central system asked.
type cpHandler struct {
	mu       sync.Mutex
	asked    []string
	limit    float64
	purpose  types.ChargingProfilePurposeType
	starts   chan int
	stops    chan int
	triggers chan string
}

func (h *cpHandler) note(s string) {
	h.mu.Lock()
	h.asked = append(h.asked, s)
	h.mu.Unlock()
}

func (h *cpHandler) OnChangeAvailability(*core.ChangeAvailabilityRequest) (*core.ChangeAvailabilityConfirmation, error) {
	h.note("ChangeAvailability")
	return core.NewChangeAvailabilityConfirmation(core.AvailabilityStatusScheduled), nil
}
func (h *cpHandler) OnChangeConfiguration(r *core.ChangeConfigurationRequest) (*core.ChangeConfigurationConfirmation, error) {
	h.note(r.Key + "=" + r.Value)
	return core.NewChangeConfigurationConfirmation(core.ConfigurationStatusAccepted), nil
}
func (h *cpHandler) OnClearCache(*core.ClearCacheRequest) (*core.ClearCacheConfirmation, error) {
	return core.NewClearCacheConfirmation(core.ClearCacheStatusAccepted), nil
}
func (h *cpHandler) OnDataTransfer(*core.DataTransferRequest) (*core.DataTransferConfirmation, error) {
	return core.NewDataTransferConfirmation(core.DataTransferStatusRejected), nil
}
func (h *cpHandler) OnGetConfiguration(*core.GetConfigurationRequest) (*core.GetConfigurationConfirmation, error) {
	return core.NewGetConfigurationConfirmation(nil), nil
}
func (h *cpHandler) OnRemoteStartTransaction(r *core.RemoteStartTransactionRequest) (*core.RemoteStartTransactionConfirmation, error) {
	h.note("RemoteStart " + r.IdTag)
	h.starts <- *r.ConnectorId
	return core.NewRemoteStartTransactionConfirmation(types.RemoteStartStopStatusAccepted), nil
}
func (h *cpHandler) OnRemoteStopTransaction(r *core.RemoteStopTransactionRequest) (*core.RemoteStopTransactionConfirmation, error) {
	h.stops <- r.TransactionId
	return core.NewRemoteStopTransactionConfirmation(types.RemoteStartStopStatusAccepted), nil
}
func (h *cpHandler) OnReset(*core.ResetRequest) (*core.ResetConfirmation, error) {
	return core.NewResetConfirmation(core.ResetStatusRejected), nil
}
func (h *cpHandler) OnUnlockConnector(*core.UnlockConnectorRequest) (*core.UnlockConnectorConfirmation, error) {
	return core.NewUnlockConnectorConfirmation(core.UnlockStatusUnlocked), nil
}
func (h *cpHandler) OnSetChargingProfile(r *smartcharging.SetChargingProfileRequest) (*smartcharging.SetChargingProfileConfirmation, error) {
	h.mu.Lock()
	h.limit = r.ChargingProfile.ChargingSchedule.ChargingSchedulePeriod[0].Limit
	h.purpose = r.ChargingProfile.ChargingProfilePurpose
	h.mu.Unlock()
	return smartcharging.NewSetChargingProfileConfirmation(smartcharging.ChargingProfileStatusAccepted), nil
}
func (h *cpHandler) OnClearChargingProfile(*smartcharging.ClearChargingProfileRequest) (*smartcharging.ClearChargingProfileConfirmation, error) {
	return smartcharging.NewClearChargingProfileConfirmation(smartcharging.ClearChargingProfileStatusAccepted), nil
}
func (h *cpHandler) OnGetCompositeSchedule(*smartcharging.GetCompositeScheduleRequest) (*smartcharging.GetCompositeScheduleConfirmation, error) {
	return smartcharging.NewGetCompositeScheduleConfirmation(smartcharging.GetCompositeScheduleStatusRejected), nil
}
func (h *cpHandler) OnTriggerMessage(r *remotetrigger.TriggerMessageRequest) (*remotetrigger.TriggerMessageConfirmation, error) {
	select {
	case h.triggers <- string(r.RequestedMessage):
	default:
	}
	return remotetrigger.NewTriggerMessageConfirmation(remotetrigger.TriggerMessageStatusAccepted), nil
}

type fixture struct {
	cs   *CentralSystem
	url  string
	cfg  *config.Config
	stat map[string]*Station
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secrets.yaml"), []byte("secrets:\n  cp1: s3cret-key-cp1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(`
site: { id: lab, name: Lab, timezone: UTC }
server: { listen: ["127.0.0.1:0"], tls: { mode: off } }
storage: { path: lab.db }
secrets_file: secrets.yaml
ocpp: { listen: ["127.0.0.1:0"], meter_interval: 10s }
devices:
  - { id: carport, name: Carport, driver: ocpp, ocpp: { station_id: CP1, password_secret: cp1, connectors: 2, max_current: 16 } }
  - { id: visitor, driver: ocpp }
`), dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), filepath.Join(dir, "o.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cs := New(cfg, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cs.Start([]net.Listener{ln})
	t.Cleanup(cs.Stop)
	fx := &fixture{cs: cs, url: "ws://" + ln.Addr().String() + "/ocpp", cfg: cfg, stat: map[string]*Station{}}
	for i := range cfg.Devices {
		st, err := cs.Station(&cfg.Devices[i])
		if err != nil {
			t.Fatal(err)
		}
		fx.stat[cfg.Devices[i].ID] = st
	}
	return fx
}

func dial(id, user, pass string) (ocpp16.ChargePoint, *cpHandler) {
	c := ws.NewClient()
	if user != "" {
		c.SetBasicAuth(user, pass)
	}
	cp := ocpp16.NewChargePoint(id, nil, c)
	h := &cpHandler{starts: make(chan int, 4), stops: make(chan int, 4), triggers: make(chan string, 16)}
	cp.SetCoreHandler(h)
	cp.SetSmartChargingHandler(h)
	cp.SetRemoteTriggerHandler(h)
	return cp, h
}

func values(s []model.Sample) map[string]model.Value {
	out := map[string]model.Value{}
	for _, x := range s {
		out[x.Key.Quantity()] = x.Value
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAdmission(t *testing.T) {
	fx := newFixture(t)
	base := strings.Replace(fx.url, "ws://", "http://", 1)
	for path, want := range map[string]int{"/ocpp/NOPE": http.StatusNotFound, "/ocpp/CP1": http.StatusUnauthorized, "/ocpp/": http.StatusNotFound} {
		req, _ := http.NewRequest("GET", base[:strings.LastIndex(base, "/ocpp")]+path, nil)
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Sec-WebSocket-Version", "13")
		req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		req.Header.Set("Sec-WebSocket-Protocol", "ocpp1.6")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, resp.StatusCode, want)
		}
	}
	cp, _ := dial("CP1", "CP1", "wrong")
	if err := cp.Start(fx.url); err == nil {
		cp.Stop()
		t.Fatal("a wrong password must be refused")
	}
	// A station without a password is let in by its identity.
	cp, _ = dial("visitor", "", "")
	if err := cp.Start(fx.url); err != nil {
		t.Fatal(err)
	}
	defer cp.Stop()
	eventually(t, "visitor online", func() bool { return fx.stat["visitor"].Connect(context.Background()) == nil })
}

func TestChargingSession(t *testing.T) {
	fx := newFixture(t)
	st := fx.stat["carport"]
	if err := st.Connect(context.Background()); err == nil {
		t.Fatal("a station that has not connected is offline")
	}
	cp, h := dial("CP1", "CP1", "s3cret-key-cp1")
	if err := cp.Start(fx.url); err != nil {
		t.Fatal(err)
	}
	defer cp.Stop()
	conf, err := cp.BootNotification("ACME 22", "ACME", func(r *core.BootNotificationRequest) { r.FirmwareVersion = "1.2.3" })
	if err != nil || conf.Status != core.RegistrationStatusAccepted || conf.Interval != 60 {
		t.Fatalf("boot: %+v %v", conf, err)
	}
	// Asked for meter values every 10 s, and for the status.
	eventually(t, "configuration", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, a := range h.asked {
			if a == "MeterValueSampleInterval=10" {
				return true
			}
		}
		return false
	})
	if _, err := cp.StatusNotification(1, core.NoError, core.ChargePointStatusPreparing); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	v := map[string]model.Value{}
	eventually(t, "status", func() bool {
		s, err := st.Poll(ctx)
		v = values(s)
		return err == nil && v["c1.status"].Text() == "Preparing"
	})
	if !v["c1.connected"].IsTrue() || v["c1.charging"].IsTrue() || v["model"].Text() != "ACME 22" || v["c1.power"] != model.Number(0) ||
		v["min_current"] != model.Number(6) || v["max_current"] != model.Number(16) {
		t.Fatalf("points %v", v)
	}

	// A remote start, and the transaction the station then begins.
	res, err := st.Execute(ctx, adapter.Command{Action: ActionStart, Channel: 1})
	if err != nil || !strings.Contains(res.Message, "accepted") {
		t.Fatalf("start: %+v %v", res, err)
	}
	if n := <-h.starts; n != 1 {
		t.Fatalf("remote start on connector %d", n)
	}
	tc, err := cp.StartTransaction(1, "dc-ems", 1000, types.NewDateTime(time.Now()))
	if err != nil || tc.IdTagInfo.Status != types.AuthorizationStatusAccepted || tc.TransactionId == 0 {
		t.Fatalf("start transaction: %+v %v", tc, err)
	}
	if _, err := cp.StatusNotification(1, core.NoError, core.ChargePointStatusCharging); err != nil {
		t.Fatal(err)
	}
	sv := func(m types.Measurand, ph types.Phase, unit types.UnitOfMeasure, val string) types.SampledValue {
		return types.SampledValue{Value: val, Measurand: m, Phase: ph, Unit: unit}
	}
	if _, err := cp.MeterValues(1, []types.MeterValue{{Timestamp: types.NewDateTime(time.Now()), SampledValue: []types.SampledValue{
		sv(types.MeasurandEnergyActiveImportRegister, "", types.UnitOfMeasureKWh, "1.5"),
		sv(types.MeasurandPowerActiveImport, "", types.UnitOfMeasureW, "7400"),
		sv(types.MeasurandCurrentImport, types.PhaseL1, types.UnitOfMeasureA, "10.7"),
		sv(types.MeasurandCurrentImport, types.PhaseL2, types.UnitOfMeasureA, "10.6"),
		sv(types.MeasurandCurrentImport, types.PhaseL3, types.UnitOfMeasureA, "10.8"),
		sv(types.MeasurandVoltage, types.PhaseL1N, types.UnitOfMeasureV, "231"),
	}}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "meter values", func() bool {
		s, err := st.Poll(ctx)
		v = values(s)
		return err == nil && v["c1.power"] == model.Number(7.4)
	})
	if v["c1.energy"] != model.Number(1.5) || v["c1.session_energy"] != model.Number(0.5) || v["c1.current_l3"] != model.Number(10.8) ||
		v["c1.voltage_l1"] != model.Number(231) || !v["c1.charging"].IsTrue() || v["c1.transaction"] != model.Number(float64(tc.TransactionId)) {
		t.Fatalf("points %v", v)
	}
	// Connector 2 has said nothing: no status, zero power.
	if v["c2.power"] != model.Number(0) || v["c2.status"].Text() != "" {
		t.Fatalf("connector 2: %v %v", v["c2.power"], v["c2.status"])
	}

	// A current limit as a TxDefaultProfile, bounded by the device.
	if _, err := st.Execute(ctx, adapter.Command{Action: ActionSetCurrent, Channel: 1, Value: model.Number(20)}); err == nil {
		t.Fatal("20 A is above max_current")
	}
	res, err = st.Execute(ctx, adapter.Command{Action: ActionSetCurrent, Channel: 1, Value: model.Number(10)})
	if err != nil || len(res.Expect) != 1 {
		t.Fatalf("set current: %+v %v", res, err)
	}
	h.mu.Lock()
	limit, purpose := h.limit, h.purpose
	h.mu.Unlock()
	if limit != 10 || purpose != types.ChargingProfilePurposeTxDefaultProfile {
		t.Fatalf("profile %v %v", limit, purpose)
	}
	s, _ := st.Poll(ctx)
	if !res.Expect[0].Met(values(s)["c1.limit"]) {
		t.Fatalf("limit not shown: %v", values(s)["c1.limit"])
	}

	// A remote stop; the station ends the transaction.
	res, err = st.Execute(ctx, adapter.Command{Action: ActionStop, Channel: 1})
	if err != nil {
		t.Fatal(err)
	}
	if tx := <-h.stops; tx != tc.TransactionId {
		t.Fatalf("remote stop of %d", tx)
	}
	if _, err := cp.StopTransaction(2000, types.NewDateTime(time.Now()), tc.TransactionId); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the stop", func() bool {
		s, _ := st.Poll(ctx)
		return res.Expect[0].Met(values(s)["c1.transaction"])
	})
	if _, err := st.Execute(ctx, adapter.Command{Action: ActionStop, Channel: 1}); err == nil {
		t.Fatal("no transaction runs")
	}
	msg, err := st.Execute(ctx, adapter.Command{Action: ActionAvailability, Channel: 0, Value: model.Bool(false)})
	if err != nil || !strings.Contains(msg.Message, "when the transaction ends") {
		t.Fatalf("availability: %+v %v", msg, err)
	}
	if _, err := st.Execute(ctx, adapter.Command{Action: ActionReset, Value: model.String("soft")}); err == nil {
		t.Fatal("the station refused the reset")
	}
	// The transaction ids carry on after a restart.
	if v, ok, _ := fx.cs.db.GetKV(ctx, "ocpp.next_tx"); !ok || v == "" {
		t.Fatal("the next transaction id is not kept")
	}
}
