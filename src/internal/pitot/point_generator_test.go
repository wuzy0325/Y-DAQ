package pitot

import (
	"fmt"
	"testing"

	"yx-daq/internal/types"
)

func TestGeneratePoints_Line(t *testing.T) {
	cfg := types.PitotTraversalConfig{
		Layout: types.TraversalLayout{
			Pattern: types.TraversalPatternLine,
			Line:    &types.LineLayout{Start: 0, End: 10, Step: 5},
		},
	}
	points, err := generatePoints(cfg)
	if err != nil {
		t.Fatalf("generatePoints failed: %v", err)
	}
	if len(points) != 3 {
		t.Fatalf("期望 3 个点位, got %d", len(points))
	}
	for i, p := range points {
		if p.Y != 0 {
			t.Fatalf("直线布点 Y 应恒为 0, got %v", p.Y)
		}
		if p.ID != fmt.Sprintf("pt-%d", i) {
			t.Fatalf("点位 ID 不连续: %s", p.ID)
		}
	}
}

func TestGeneratePoints_Rectangle(t *testing.T) {
	cfg := types.PitotTraversalConfig{
		Layout: types.TraversalLayout{
			Pattern: types.TraversalPatternRectangle,
			Rectangle: &types.RectangleLayout{
				XMin: 0, XMax: 10, YMin: 0, YMax: 10,
				XSteps: []types.StepSegment{{Start: 0, End: 10, Step: 5}},
				YSteps: []types.StepSegment{{Start: 0, End: 10, Step: 10}},
			},
		},
	}
	points, err := generatePoints(cfg)
	if err != nil {
		t.Fatalf("generatePoints failed: %v", err)
	}
	if len(points) != 6 {
		t.Fatalf("3 个 X × 2 个 Y 期望 6 点, got %d", len(points))
	}
}

func TestGeneratePoints_Fan(t *testing.T) {
	cfg := types.PitotTraversalConfig{
		Layout: types.TraversalLayout{
			Pattern: types.TraversalPatternFan,
			Fan: &types.FanLayout{
				RSteps:     []types.StepSegment{{Start: 0, End: 10, Step: 5}},
				ThetaSteps: []types.StepSegment{{Start: 0, End: 30, Step: 15}},
			},
		},
	}
	points, err := generatePoints(cfg)
	if err != nil {
		t.Fatalf("generatePoints failed: %v", err)
	}
	if len(points) != 9 {
		t.Fatalf("3 个 R × 3 个 θ 期望 9 点, got %d", len(points))
	}
	if points[1].X != 0 || points[1].Y != 15 {
		t.Fatalf("扇面点位应为 (R,θ), got %+v", points[1])
	}
}

func TestGeneratePoints_Empty(t *testing.T) {
	cfg := types.PitotTraversalConfig{
		Layout: types.TraversalLayout{Pattern: types.TraversalPatternCustom},
	}
	if _, err := generatePoints(cfg); err == nil {
		t.Fatal("空布点应返回错误")
	}
}
