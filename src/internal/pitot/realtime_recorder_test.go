package pitot

import (
	"os"
	"strings"
	"testing"

	"yx-daq/internal/types"
)

func TestRealtimeRecorder_WritesImpactAndDynamicPressure(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/pitot-realtime.csv"
	r := NewRealtimeRecorder()
	if err := r.Start(path, map[string]ProbePrecision{
		"probe1": {Pt: 2, Ps: 2, PAtm: 1, TAtm: 1},
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// 重复 Start 应返回中文错误
	if err := r.Start(path, nil); err == nil || !strings.Contains(err.Error(), "已在录制中") {
		t.Fatalf("重复 Start 应返回中文错误, got: %v", err)
	}
	r.Record(types.PitotTraversalRealtimeEvent{
		TaskID: "t1", PointID: "pt-0", Phase: "acquiring",
		ProbeRealtime: []types.PitotProbeRealtimeItem{{
			ProbeID: "probe1",
			RawData: types.PitotRawData{Pt: 1000, Ps: 0, PAtm: 101325, TAtm: 20},
			InterpResult: types.PitotInterpolationResult{
				PtAbs: 102325, PsAbs: 101325,
				ImpactPressure: 1000, DynamicPressure: 999.9,
				Density: 1.2, SATProbe: 293.15, SoundSpeed: 343.2,
				MachProbe: 0.1, VelocityProbe: 40.8, Valid: true,
			},
		}},
	})
	r.Stop()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取录制文件失败: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "冲击压Pt-Ps") || !strings.Contains(content, "动压q") {
		t.Fatalf("录制表头缺少冲击压/动压列: %s", content)
	}
	if !strings.Contains(content, "1000.000") || !strings.Contains(content, "999.900") {
		t.Fatalf("录制未写入冲击压/动压数值: %s", content)
	}
}
