package ionlan

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

const spectrumLen = 51

// latestMs bounds times: later values are not clock readings (3000-01-01).
const latestMs = 32503680000000

type rawPage map[string]json.RawMessage

func number(obj map[string]any, key, where string) (float64, error) {
	v, ok := obj[key].(float64)
	if !ok || math.IsNaN(v) {
		return 0, &DecodeError{What: fmt.Sprintf("the %s has no number for %q", where, key)}
	}
	return v, nil
}

// DecodeMeasurements decodes a pageMData answer the way the ion-lan
// libraries do, so that all three agree on every fixture.
func DecodeMeasurements(raw []byte) (Measurements, error) {
	var page struct {
		VrmsPE *float64         `json:"vrms_pe"`
		MData  []map[string]any `json:"m_data"`
		Meta   map[string]any   `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return Measurements{}, &DecodeError{What: "the live data is not a JSON object"}
	}
	if len(page.MData) < Channels {
		return Measurements{}, &DecodeError{What: "the live data does not have four channels"}
	}
	modes := channelModes(page.Meta)
	m := Measurements{Channels: make([]Channel, 0, Channels)}
	if page.VrmsPE != nil {
		m.NeutralEarthVoltage = *page.VrmsPE
	}
	if s, ok := page.Meta["dataState"].(string); ok {
		m.DataState = s
		m.Stale = s == "old" || s == "very_old"
	}
	for i := 0; i < Channels; i++ {
		row := page.MData[i]
		if row == nil {
			return Measurements{}, &DecodeError{What: fmt.Sprintf("the reading of channel %d is not an object", i+1)}
		}
		where := fmt.Sprintf("reading of channel %d", i+1)
		ch := Channel{Channel: i + 1, Mode: modes[i]}
		relay, err := number(row, "relay", where)
		if err != nil {
			return Measurements{}, err
		}
		if relay != math.Trunc(relay) {
			return Measurements{}, &DecodeError{What: fmt.Sprintf("the %s has %v for \"relay\", not a whole number", where, relay)}
		}
		ch.RelayStatus = int(relay)
		ch.RelayOn = ch.RelayStatus&1 == 1 // 8 and 0 are off, 9 and 1 are on
		fields := []struct {
			key string
			dst *float64
		}{
			{"vrms", &ch.Voltage}, {"irms", &ch.Current}, {"pactive", &ch.ActivePower},
			{"papparent", &ch.ApparentPower}, {"pfactor", &ch.PowerFactor}, {"freq", &ch.Frequency},
			{"eap", &ch.EnergyImported}, {"eam", &ch.EnergyExported}, {"vthds", &ch.VoltageTHD}, {"ithds", &ch.CurrentTHD},
		}
		for _, f := range fields {
			if *f.dst, err = number(row, f.key, where); err != nil {
				return Measurements{}, err
			}
		}
		if i == 0 {
			ms, err := number(row, "time", where)
			if err != nil {
				return Measurements{}, err
			}
			if !(ms > -latestMs && ms < latestMs) || ms != math.Trunc(ms) {
				return Measurements{}, &DecodeError{What: fmt.Sprintf("a time out of range: %v ms", ms)}
			}
			m.Time = time.UnixMilli(int64(ms)).UTC()
		}
		m.Channels = append(m.Channels, ch)
	}
	return m, nil
}

func channelModes(meta map[string]any) [Channels]string {
	var out [Channels]string
	vals, ok := meta["relayManualState"].([]any)
	if !ok || len(vals) < Channels {
		return out
	}
	for i := 0; i < Channels; i++ {
		v, ok := vals[i].(float64)
		if !ok {
			continue
		}
		switch v {
		case 0:
			out[i] = "timetable"
		case 1:
			out[i] = "manual"
		}
	}
	return out
}

// DecodeHarmonics decodes a pageFFTData answer. The relay keeps each value
// as an unsigned 16-bit number but prints it as a signed one, so a value of
// 1 or more arrives 2 too low, as a negative number; this is undone here.
func DecodeHarmonics(raw []byte) (Harmonics, error) {
	var page map[string]any
	if err := json.Unmarshal(raw, &page); err != nil || page == nil {
		return Harmonics{}, &DecodeError{What: "the harmonics are not a JSON object"}
	}
	spectrum := func(key, where string) ([]float64, error) {
		list, ok := page[key].([]any)
		if !ok || len(list) != spectrumLen {
			return nil, &DecodeError{What: fmt.Sprintf("the %s is not a list of %d numbers", where, spectrumLen)}
		}
		out := make([]float64, spectrumLen)
		for i, v := range list {
			f, ok := v.(float64)
			if !ok || math.IsNaN(f) {
				return nil, &DecodeError{What: fmt.Sprintf("the %s is not a list of %d numbers", where, spectrumLen)}
			}
			if f < 0 {
				f += 2
			}
			out[i] = f
		}
		return out, nil
	}
	h := Harmonics{}
	for i := 0; i < Channels; i++ {
		v, err := spectrum(fmt.Sprintf("fft_v%d", i), fmt.Sprintf("voltage spectrum of channel %d", i+1))
		if err != nil {
			return Harmonics{}, err
		}
		c, err := spectrum(fmt.Sprintf("fft_i%d", i), fmt.Sprintf("current spectrum of channel %d", i+1))
		if err != nil {
			return Harmonics{}, err
		}
		h.Channels = append(h.Channels, ChannelHarmonics{Channel: i + 1, Voltage: v, Current: c})
	}
	if meta, ok := page["_meta"].(map[string]any); ok {
		s, _ := meta["dataState"].(string)
		h.Stale = s == "old" || s == "very_old"
	}
	return h, nil
}

// DecodeRelayState decodes the {"desired":{...},"reported":{...}} body of
// /api/relays.
func DecodeRelayState(raw []byte) (RelayState, error) {
	var body struct {
		Desired  map[string]*bool `json:"desired"`
		Reported map[string]bool  `json:"reported"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.Reported == nil {
		return RelayState{}, &DecodeError{What: "the relay state has no reported positions"}
	}
	var s RelayState
	for i := 0; i < Channels; i++ {
		k := fmt.Sprintf("channel_%d", i+1)
		on, ok := body.Reported[k]
		if !ok {
			return RelayState{}, &DecodeError{What: "the relay state has no position for " + k}
		}
		s.Reported[i] = on
		s.Desired[i] = body.Desired[k]
	}
	return s, nil
}
