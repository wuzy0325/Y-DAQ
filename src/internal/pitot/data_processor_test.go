package pitot

import (
	"math"
	"testing"

	"yx-daq/internal/types"
)

func makeUnitProbe() types.PitotProbeConfig {
	return types.PitotProbeConfig{
		ProbeID: "probe1",
		Enabled: true,
		ProbeChannels: []types.PitotProbeChannelConfig{
			{Name: "Pt", Role: types.RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
			{Name: "Ps", Role: types.RolePitot_Ps, DeviceID: "d1", Channel: 1, Enabled: true},
		},
		PAtmSource: types.PitotAtmSource{Mode: types.PitotSourceDevice, DeviceID: "d2", Channel: 2},
		TAtmSource: types.PitotAtmSource{Mode: types.PitotSourceDevice, DeviceID: "d3", Channel: 3},
	}
}

func TestDataProcessor_ConvertsChannelUnitsToSI(t *testing.T) {
	dp := NewDataProcessor()
	dp.SetBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		switch deviceID {
		case "d1":
			return map[int]float64{0: 1.0, 1: -0.5}, 1, nil
		case "d2":
			return map[int]float64{2: 101.325}, 2, nil
		case "d3":
			return map[int]float64{3: 293.15}, 3, nil
		}
		return nil, 0, nil
	})
	dp.SetChannelUnitGetter(func(deviceID string, channel int) (string, bool) {
		switch {
		case deviceID == "d1":
			return "kPa", true // 1 kPa = 1000 Pa
		case deviceID == "d2":
			return "kPa", true // 101.325 kPa = 101325 Pa
		case deviceID == "d3":
			return "K", true // 293.15 K = 20 ℃
		}
		return "", false
	})

	results, _, err := dp.ReadAllProbesRawData([]types.PitotProbeConfig{makeUnitProbe()})
	if err != nil {
		t.Fatalf("ReadAllProbesRawData failed: %v", err)
	}
	raw := results[0]
	if raw == nil {
		t.Fatal("探针数据不应为空")
	}
	if math.Abs(raw.Pt-1000) > 1e-9 {
		t.Fatalf("Pt 期望 1000 Pa, got %.6f", raw.Pt)
	}
	if math.Abs(raw.Ps-(-500)) > 1e-9 {
		t.Fatalf("Ps 期望 -500 Pa, got %.6f", raw.Ps)
	}
	if math.Abs(raw.PAtm-101325) > 1e-9 {
		t.Fatalf("PAtm 期望 101325 Pa, got %.6f", raw.PAtm)
	}
	if math.Abs(raw.TAtm-20) > 1e-9 {
		t.Fatalf("TAtm 期望 20 ℃, got %.6f", raw.TAtm)
	}
}

func TestDataProcessor_UnsupportedPressureUnitReturnsError(t *testing.T) {
	dp := NewDataProcessor()
	dp.SetBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: 1, 1: 0}, 1, nil
	})
	dp.SetChannelUnitGetter(func(deviceID string, channel int) (string, bool) {
		return "℃", true // 压力通道误配温度单位
	})

	_, _, err := dp.ReadAllProbesRawData([]types.PitotProbeConfig{types.PitotProbeConfig{
		ProbeID: "probe1",
		Enabled: true,
		ProbeChannels: []types.PitotProbeChannelConfig{
			{Name: "Pt", Role: types.RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
			{Name: "Ps", Role: types.RolePitot_Ps, DeviceID: "d1", Channel: 1, Enabled: true},
		},
		PAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 101325},
		TAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 20},
	}})
	if err == nil {
		t.Fatal("压力通道使用温度单位时应返回换算错误")
	}
}
