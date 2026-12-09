package types

import (
	"fmt"
	"strings"
	"testing"
)

// makeValidPitotConfig 构造能通过 Validate 的最小皮托管配置
func makeValidPitotConfig(t *testing.T) PitotTraversalConfig {
	t.Helper()
	return PitotTraversalConfig{
		Name:            "皮托管测试",
		DwellTimeMs:     1000,
		SamplesPerPoint: 1,
		MotionTimeoutMs: 30000,
		Probes: []PitotProbeConfig{
			{
				ProbeID: "probe1",
				Enabled: true,
				ProbeChannels: []PitotProbeChannelConfig{
					{Name: "Pt", Role: RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
					{Name: "Ps", Role: RolePitot_Ps, DeviceID: "d1", Channel: 1, Enabled: true},
				},
				MotionX:    PitotMotionAxisMapping{ControllerID: "c1", Axis: AxisX},
				MotionY:    PitotMotionAxisMapping{ControllerID: "c1", Axis: AxisY},
				PAtmSource: PitotAtmSource{Mode: PitotSourceManual, ManualValue: 101325},
				TAtmSource: PitotAtmSource{Mode: PitotSourceManual, ManualValue: 20},
			},
		},
		Layout: TraversalLayout{
			Pattern: TraversalPatternRectangle,
			Rectangle: &RectangleLayout{
				XMin: 0, XMax: 10, YMin: 0, YMax: 10,
				XSteps: []StepSegment{{Start: 0, End: 10, Step: 10}},
				YSteps: []StepSegment{{Start: 0, End: 10, Step: 10}},
			},
		},
		SavePath:     t.TempDir(),
		SaveFileName: "pitot-test",
	}
}

func TestPitotTraversalConfig_Validate_OK(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.DataMode = "unknown"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("有效配置不应报错: %v", err)
	}
	if cfg.DataMode != PitotDataModeAverage {
		t.Fatalf("未知 dataMode 应归一化为 average, got %q", cfg.DataMode)
	}
}

func TestPitotTraversalConfig_Validate_MissingPressureRole(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.Probes[0].ProbeChannels = []PitotProbeChannelConfig{
		{Name: "Pt", Role: RolePitot_Pt, DeviceID: "d1", Channel: 0, Enabled: true},
	}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "pitot.ps") {
		t.Fatalf("缺少 Ps 通道应报错, got: %v", err)
	}
}

func TestPitotTraversalConfig_Validate_ManualPAtmMustBePositive(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.Probes[0].PAtmSource.ManualValue = 0
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "手动大气压") {
		t.Fatalf("手动大气压为 0 应报错, got: %v", err)
	}
}

func TestPitotTraversalConfig_Validate_DeviceSourceNeedsDevice(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.Probes[0].TAtmSource = PitotAtmSource{Mode: PitotSourceDevice, Channel: 3}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "气流温度数据源未选择采集设备") {
		t.Fatalf("设备模式未选设备应报错, got: %v", err)
	}
}

func TestPitotTraversalConfig_Validate_LineSkipsYMotion(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.Layout = TraversalLayout{
		Pattern: TraversalPatternLine,
		Line:    &LineLayout{Start: 0, End: 10, Step: 5},
	}
	cfg.Probes[0].MotionY = PitotMotionAxisMapping{}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("直线布点不应要求 Y 轴配置: %v", err)
	}
}

func TestPitotTraversalConfig_Validate_NoProbe(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.Probes = nil
	if err := cfg.Validate(); err == nil {
		t.Fatal("无探针配置应报错")
	}
}

func TestPitotTraversalConfig_Validate_TooManyProbes(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	probe := cfg.Probes[0]
	for i := 0; i < MaxPitotProbes; i++ {
		p := probe
		p.ProbeID = fmt.Sprintf("probe-%d", i)
		cfg.Probes = append(cfg.Probes, p)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "最多启用") {
		t.Fatalf("超过最大探针数应报错, got: %v", err)
	}
}

func TestPitotTraversalConfig_ApplySharedMotion(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.SharedMotion = true
	cfg.SharedMotionX = PitotMotionAxisMapping{ControllerID: "shared", Axis: AxisX}
	cfg.SharedMotionY = PitotMotionAxisMapping{ControllerID: "shared", Axis: AxisU}

	applied := cfg.ApplySharedMotion()
	if applied.Probes[0].MotionX.ControllerID != "shared" || applied.Probes[0].MotionY.Axis != AxisU {
		t.Fatalf("共用轴位未应用到探针: %+v", applied.Probes[0])
	}
	if cfg.Probes[0].MotionX.ControllerID != "c1" {
		t.Fatal("ApplySharedMotion 不应修改原配置")
	}
}

func TestPitotTraversalConfig_Validate_SharedMotionNeedsAxis(t *testing.T) {
	cfg := makeValidPitotConfig(t)
	cfg.SharedMotion = true
	cfg.SharedMotionX = PitotMotionAxisMapping{}
	cfg.SharedMotionY = PitotMotionAxisMapping{ControllerID: "c1", Axis: AxisY}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "共用轴位") {
		t.Fatalf("共用轴位缺 X 轴应报错, got: %v", err)
	}
}
