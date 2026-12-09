package pitot

import (
	"sync"
	"testing"

	"yx-daq/internal/types"
)

func testProbe(probeID, controllerID string) types.PitotProbeConfig {
	return types.PitotProbeConfig{
		ProbeID: probeID,
		Enabled: true,
		MotionX: types.PitotMotionAxisMapping{ControllerID: controllerID, Axis: types.AxisX},
		MotionY: types.PitotMotionAxisMapping{ControllerID: controllerID, Axis: types.AxisY},
	}
}

func TestMotionCoordinator_RectangleMovesBothAxesParallel(t *testing.T) {
	var mu sync.Mutex
	moves := make(map[string]float64)
	mover := func(controllerID string, axis types.AxisName, position float64) error {
		mu.Lock()
		moves[controllerID+"|"+string(axis)] = position
		mu.Unlock()
		return nil
	}
	mc := NewMotionCoordinator(mover, nil)
	layout := types.TraversalLayout{
		Pattern: types.TraversalPatternRectangle,
		Rectangle: &types.RectangleLayout{
			XMin: 0, XMax: 10, YMin: 0, YMax: 10,
			XSteps: []types.StepSegment{{Start: 0, End: 10, Step: 10}},
			YSteps: []types.StepSegment{{Start: 0, End: 10, Step: 10}},
		},
	}
	if err := mc.MoveAllProbesToPoint(
		types.TraversalPoint{ID: "p", X: 10, Y: 20},
		[]types.PitotProbeConfig{testProbe("probe1", "c1"), testProbe("probe2", "c2")},
		layout, 1000,
	); err != nil {
		t.Fatalf("MoveAllProbesToPoint failed: %v", err)
	}
	if len(moves) != 4 {
		t.Fatalf("2 探针 × 2 轴期望 4 次移动, got %d: %+v", len(moves), moves)
	}
	if moves["c1|X"] != 10 || moves["c1|Y"] != 20 {
		t.Fatalf("移动目标不正确: %+v", moves)
	}
}

func TestMotionCoordinator_LineSkipsY(t *testing.T) {
	var mu sync.Mutex
	movedAxes := make(map[types.AxisName]bool)
	mover := func(controllerID string, axis types.AxisName, position float64) error {
		mu.Lock()
		movedAxes[axis] = true
		mu.Unlock()
		return nil
	}
	mc := NewMotionCoordinator(mover, nil)
	layout := types.TraversalLayout{
		Pattern: types.TraversalPatternLine,
		Line:    &types.LineLayout{Start: 0, End: 10, Step: 10},
	}
	if err := mc.MoveAllProbesToPoint(
		types.TraversalPoint{ID: "p", X: 10, Y: 0},
		[]types.PitotProbeConfig{testProbe("probe1", "c1")},
		layout, 1000,
	); err != nil {
		t.Fatalf("MoveAllProbesToPoint failed: %v", err)
	}
	if !movedAxes[types.AxisX] {
		t.Fatal("直线布点应移动 MotionX")
	}
	if movedAxes[types.AxisY] {
		t.Fatal("直线布点不应移动 MotionY")
	}
}

func TestMotionCoordinator_PhysicalAxisConflict(t *testing.T) {
	mover := func(controllerID string, axis types.AxisName, position float64) error { return nil }
	mc := NewMotionCoordinator(mover, nil)
	layout := types.TraversalLayout{
		Pattern: types.TraversalPatternRectangle,
		Rectangle: &types.RectangleLayout{
			XMin: 0, XMax: 10, YMin: 0, YMax: 10,
			XSteps: []types.StepSegment{{Start: 0, End: 10, Step: 10}},
			YSteps: []types.StepSegment{{Start: 0, End: 10, Step: 10}},
		},
	}
	// 两根探针共用同一物理轴，但要求移动到不同位置 → 冲突
	p1 := testProbe("probe1", "c1")
	p2 := testProbe("probe2", "c1")
	p2.MotionY = types.PitotMotionAxisMapping{ControllerID: "c1", Axis: types.AxisX}
	err := mc.MoveAllProbesToPoint(
		types.TraversalPoint{ID: "p", X: 10, Y: 20},
		[]types.PitotProbeConfig{p1, p2},
		layout, 1000,
	)
	if err == nil {
		t.Fatal("同一物理轴不同目标应报冲突")
	}
}

func TestDedupeMoveTasks_SameAxisSameTarget(t *testing.T) {
	tasks := []moveTask{
		{probeID: "probe1", direction: "X", controllerID: "c1", axis: types.AxisX, target: 10},
		{probeID: "probe2", direction: "X", controllerID: "c1", axis: types.AxisX, target: 10},
	}
	deduped, err := dedupeMoveTasks(tasks)
	if err != nil {
		t.Fatalf("同轴同目标不应报错: %v", err)
	}
	if len(deduped) != 1 {
		t.Fatalf("同轴同目标应合并为 1 条, got %d", len(deduped))
	}
}
