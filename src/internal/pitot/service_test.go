package pitot

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yx-daq/internal/types"
)

func TestService_Start_ValidateFail(t *testing.T) {
	service := NewPitotTraversalService(newMockPitotPublisher())
	cfg := makeTestPitotConfig(t)
	cfg.Probes = nil
	if _, err := service.Start(cfg); err == nil {
		t.Fatal("无探针配置时 Start 应返回错误")
	}
}

func TestService_RunSinglePoint_CalculatesVelocityAndWritesCSV(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)

	service.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		return nil
	})
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		// Pt=980.665Pa 表压、Ps=0 → 15℃ 海平面下约 40m/s（不可压缩）
		return map[int]float64{0: 980.665, 1: 0}, 1, nil
	})
	service.SetChannelPrecisionGetter(func(deviceID string, channel int) (int, bool) {
		return 3, true
	})

	cfg := makeTestPitotConfig(t)
	if _, err := service.Start(cfg); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	select {
	case <-publisher.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待测试完成超时")
	}

	completes := publisher.completeEvents()
	if len(completes) != 1 {
		t.Fatalf("期望 1 个完成事件, got %d", len(completes))
	}
	evt := completes[0]
	if evt.Status != types.TraversalStatusCompleted {
		t.Fatalf("期望状态 completed, got %s", evt.Status)
	}
	points := evt.ProbeDataPoints["probe1"]
	if len(points) != 1 {
		t.Fatalf("期望 probe1 1 个数据点, got %d", len(points))
	}
	dp := points[0]
	if !dp.InterpResult.Valid {
		t.Fatalf("解析结果应有效, got error: %s", dp.InterpResult.ErrorMsg)
	}
	if dp.InterpResult.Compressible {
		t.Fatal("40m/s 应走低速不可压缩公式")
	}
	if math.Abs(dp.InterpResult.VelocityProbe-40) > 0.05 {
		t.Fatalf("流速期望约 40m/s, got %.4f", dp.InterpResult.VelocityProbe)
	}
	if dp.RawData.PAtm != 101325 || dp.RawData.TAtm != 15 {
		t.Fatalf("大气数据未正确透传: %+v", dp.RawData)
	}
	if dp.XControllerName != "c1" {
		t.Fatalf("未注入机构名 getter 时应回退 ID, got %q", dp.XControllerName)
	}

	// CSV 表头 + 1 行数据
	csvPath := filepath.Join(cfg.SavePath, "pitot-test_probe1.csv")
	data, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatalf("读取 CSV 失败: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "流速V") || !strings.Contains(content, "计算模式") {
		t.Fatalf("CSV 表头缺少皮托管字段: %s", content)
	}
	if !strings.Contains(content, "不可压缩") {
		t.Fatalf("CSV 应记录计算模式为不可压缩: %s", content)
	}

	// 完成后状态应为 completed
	if st := service.GetStatus(); st.Status != types.TraversalStatusCompleted {
		t.Fatalf("完成后状态期望 completed, got %s", st.Status)
	}
}

func TestService_RunCompressiblePoint(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)

	service.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		return nil
	})
	// Ma=0.6 的总静压比，Ps=0、PAtm=101325、T=15℃
	ptAbs := 101325.0 * math.Pow(1+0.2*0.6*0.6, 3.5)
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: ptAbs - 101325.0, 1: 0}, 1, nil
	})

	cfg := makeTestPitotConfig(t)
	if _, err := service.Start(cfg); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	select {
	case <-publisher.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待测试完成超时")
	}

	points := publisher.completeEvents()[0].ProbeDataPoints["probe1"]
	if len(points) != 1 {
		t.Fatalf("期望 1 个数据点, got %d", len(points))
	}
	r := points[0].InterpResult
	if !r.Valid || !r.Compressible {
		t.Fatalf("Ma=0.6 应走可压缩公式且结果有效, got valid=%v compressible=%v err=%s", r.Valid, r.Compressible, r.ErrorMsg)
	}
	if math.Abs(r.MachProbe-0.6) > 1e-6 {
		t.Fatalf("马赫数期望 0.6, got %.6f", r.MachProbe)
	}
}

func TestService_RunMultiProbe_IndependentResults(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)
	service.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		return nil
	})
	// d1 通道 0/1：Pt=980.665/Ps=0；d2 通道 2/3：Pt=3922.66/Ps=0（约 80m/s）
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		if deviceID == "d1" {
			return map[int]float64{0: 980.665, 1: 0}, 1, nil
		}
		return map[int]float64{2: 3922.66, 3: 0}, 2, nil
	})

	cfg := makeTestPitotConfig(t)
	cfg.Probes = append(cfg.Probes, types.PitotProbeConfig{
		ProbeID: "probe2",
		Enabled: true,
		ProbeChannels: []types.PitotProbeChannelConfig{
			{Name: "Pt", Role: types.RolePitot_Pt, DeviceID: "d2", Channel: 2, Enabled: true},
			{Name: "Ps", Role: types.RolePitot_Ps, DeviceID: "d2", Channel: 3, Enabled: true},
		},
		MotionX:    types.PitotMotionAxisMapping{ControllerID: "c2", Axis: types.AxisX},
		MotionY:    types.PitotMotionAxisMapping{ControllerID: "c2", Axis: types.AxisY},
		PAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 101325},
		TAtmSource: types.PitotAtmSource{Mode: types.PitotSourceManual, ManualValue: 15},
	})
	if _, err := service.Start(cfg); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	select {
	case <-publisher.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待测试完成超时")
	}

	points := publisher.completeEvents()[0].ProbeDataPoints
	if len(points) != 2 || len(points["probe1"]) != 1 || len(points["probe2"]) != 1 {
		t.Fatalf("两探针应各有 1 个数据点, got %+v", points)
	}
	v1 := points["probe1"][0].InterpResult.VelocityProbe
	v2 := points["probe2"][0].InterpResult.VelocityProbe
	if math.Abs(v1-40) > 0.05 || math.Abs(v2-80) > 0.2 {
		t.Fatalf("两探针流速应独立解析: v1=%.3f v2=%.3f", v1, v2)
	}
	for _, probeID := range []string{"probe1", "probe2"} {
		csvPath := filepath.Join(cfg.SavePath, "pitot-test_"+probeID+".csv")
		if _, err := os.Stat(csvPath); err != nil {
			t.Fatalf("探针%s CSV 未生成: %v", probeID, err)
		}
	}
}

func TestService_Stop_Idle(t *testing.T) {
	publisher := newMockPitotPublisher()
	service := NewPitotTraversalService(publisher)
	service.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		return nil
	})
	service.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		return map[int]float64{0: 980.665, 1: 0}, 1, nil
	})

	cfg := makeTestPitotConfig(t)
	cfg.Layout.CustomPoints = []types.TraversalPoint{{ID: "pt-0"}, {ID: "pt-1", X: 10}}
	cfg.DwellTimeMs = 500
	cfg.SamplesPerPoint = 1
	if _, err := service.Start(cfg); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	time.Sleep(120 * time.Millisecond)
	service.Stop()
	if st := service.GetStatus(); st.Status != types.TraversalStatusIdle {
		t.Fatalf("Stop 后状态期望 idle, got %s", st.Status)
	}
}
