package pitot

import (
	"sync"
	"testing"

	"yx-daq/internal/types"
)

// mockPitotPublisher 测试用事件发布器
type mockPitotPublisher struct {
	mu       sync.Mutex
	progress []types.PitotTraversalProgressEvent
	complete []types.PitotTraversalCompleteEvent
	errors   []types.PitotTraversalErrorEvent
	realtime []types.PitotTraversalRealtimeEvent
	doneCh   chan struct{}
}

func newMockPitotPublisher() *mockPitotPublisher {
	return &mockPitotPublisher{doneCh: make(chan struct{}, 1)}
}

func (m *mockPitotPublisher) EmitProgress(event types.PitotTraversalProgressEvent) {
	m.mu.Lock()
	m.progress = append(m.progress, event)
	m.mu.Unlock()
}

func (m *mockPitotPublisher) EmitRealtime(event types.PitotTraversalRealtimeEvent) {
	m.mu.Lock()
	m.realtime = append(m.realtime, event)
	m.mu.Unlock()
}

func (m *mockPitotPublisher) EmitComplete(event types.PitotTraversalCompleteEvent) {
	m.mu.Lock()
	m.complete = append(m.complete, event)
	m.mu.Unlock()
	select {
	case m.doneCh <- struct{}{}:
	default:
	}
}

func (m *mockPitotPublisher) EmitError(event types.PitotTraversalErrorEvent) {
	m.mu.Lock()
	m.errors = append(m.errors, event)
	m.mu.Unlock()
}

func (m *mockPitotPublisher) completeEvents() []types.PitotTraversalCompleteEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]types.PitotTraversalCompleteEvent, len(m.complete))
	copy(out, m.complete)
	return out
}

func (m *mockPitotPublisher) realtimeCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.realtime)
}

// makeTestPitotConfig 构造单点位、单探针的可运行配置
func makeTestPitotConfig(t *testing.T) types.PitotTraversalConfig {
	t.Helper()
	return types.PitotTraversalConfig{
		Name:            "皮托管集成测试",
		DwellTimeMs:     100,
		SamplesPerPoint: 1,
		MotionTimeoutMs: 1000,
		Probes: []types.PitotProbeConfig{
			{
				ProbeID: "probe1",
				Enabled: true,
				ProbeChannels: []types.PitotProbeChannelConfig{
					{Name: "Pt", Role: types.RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
					{Name: "Ps", Role: types.RolePitot_Ps, DeviceID: "d1", Channel: 1, Enabled: true},
				},
				MotionX:    types.PitotMotionAxisMapping{ControllerID: "c1", Axis: types.AxisX},
				MotionY:    types.PitotMotionAxisMapping{ControllerID: "c1", Axis: types.AxisY},
				PAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 101325},
				TAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 15},
			},
		},
		Layout: types.TraversalLayout{
			Pattern:      types.TraversalPatternCustom,
			CustomPoints: []types.TraversalPoint{{ID: "pt-0", X: 0, Y: 0}},
		},
		SavePath:     t.TempDir(),
		SaveFileName: "pitot-test",
	}
}
