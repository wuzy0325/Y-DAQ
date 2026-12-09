package pitot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yx-daq/internal/types"
)

func TestCsvWriter_WritesImpactAndDynamicPressure(t *testing.T) {
	dir := t.TempDir()
	w := NewPitotCsvWriter()
	if err := w.Initialize(dir, "pitot-test", "probe1", types.TraversalPatternRectangle, DefaultProbePrecision()); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	dp := types.PitotTraversalDataPoint{
		PointID: "pt-0", ProbeID: "probe1", X: 1.5, Y: 2.5,
		XControllerName: "c1", XAxis: types.AxisX,
		YControllerName: "c1", YAxis: types.AxisY,
		RawData: types.PitotRawData{Pt: 1000, Ps: 0, PAtm: 101325, TAtm: 20},
		InterpResult: types.PitotInterpolationResult{
			PtProbe: 1000, PsProbe: 0, PtAbs: 102325, PsAbs: 101325,
			ImpactPressure: 1000, DynamicPressure: 999.9,
			Density: 1.2, SATProbe: 293.15, SoundSpeed: 343.2,
			MachProbe: 0.1, VelocityProbe: 40.8, Compressible: false, Valid: true,
		},
		SampleCount: 3, Timestamp: 1700000000000,
	}
	if err := w.AppendPoint(dp); err != nil {
		t.Fatalf("AppendPoint failed: %v", err)
	}
	w.Close()

	data, err := os.ReadFile(filepath.Join(dir, "pitot-test_probe1.csv"))
	if err != nil {
		t.Fatalf("读取CSV失败: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "冲击压Pt-Ps") || !strings.Contains(content, "动压q") {
		t.Fatalf("CSV表头缺少冲击压/动压列: %s", content)
	}
	if !strings.Contains(content, "不可压缩") {
		t.Fatalf("CSV应记录计算模式: %s", content)
	}
	if !strings.Contains(content, "1000.000") || !strings.Contains(content, "999.900") {
		t.Fatalf("CSV未写入冲击压/动压数值: %s", content)
	}
}
