package pitot

import (
	"sync"
	"testing"
	"time"

	"yx-daq/internal/types"
)

func TestRealtimeMonitor_EmitsRealtimeEvents(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: 980.665, 1: 0}, 1, nil
	})

	cfg := makeTestPitotConfig(t)
	service.StartRealtimeMonitor(cfg)
	defer service.StopRealtimeMonitor()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if publisher.realtimeCount() > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("实时监控未在 2 秒内推送 realtime 事件")
}

func TestRealtimeMonitor_ConcurrentStartStop(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: 980.665, 1: 0}, 1, nil
	})

	cfg := makeTestPitotConfig(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				service.StartRealtimeMonitor(cfg)
				service.StopRealtimeMonitor()
			}
		}()
	}
	wg.Wait()
	service.StopRealtimeMonitor()
}

func TestRealtimeMonitor_IgnoresDisabledProbes(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: 980.665, 1: 0}, 1, nil
	})

	cfg := makeTestPitotConfig(t)
	cfg.Probes[0].Enabled = false
	service.StartRealtimeMonitor(cfg)
	time.Sleep(150 * time.Millisecond)
	service.StopRealtimeMonitor()

	if publisher.realtimeCount() != 0 {
		t.Fatalf("无启用探针时不应推送 realtime, got %d", publisher.realtimeCount())
	}
}

func TestCollectDeviceIDs(t *testing.T) {
	cfg := types.PitotTraversalConfig{
		Probes: []types.PitotProbeConfig{
			{
				ProbeID: "probe1",
				Enabled: true,
				ProbeChannels: []types.PitotProbeChannelConfig{
					{Role: types.RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
					{Role: types.RolePitot_Ps, DeviceID: "d1", Channel: 1, Enabled: true},
				},
				PAtmSource: types.PitotAtmSource{Mode: types.PitotSourceDevice, DeviceID: "d2", Channel: 2},
				TAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 20},
			},
			{
				ProbeID: "probe2",
				Enabled: false,
				ProbeChannels: []types.PitotProbeChannelConfig{
					{Role: types.RolePitot_Pt, DeviceID: "d3", Channel: 0, Enabled: true},
				},
			},
		},
	}
	ids := CollectDeviceIDs(cfg)
	if len(ids) != 2 || ids[0] != "d1" || ids[1] != "d2" {
		t.Fatalf("设备ID收集不正确: %+v", ids)
	}
}
