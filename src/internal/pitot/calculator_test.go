package pitot

import (
	"math"
	"strings"
	"testing"

	"yx-daq/internal/types"
)

const (
	testPAtm = 101325.0
	testTAtm = 15.0
)

func testStaticTempK() float64 { return testTAtm + CelsiusToKelvin }

func testSoundSpeed() float64 {
	return math.Sqrt(AirHeatCapacityRatio * AirGasConstant * testStaticTempK())
}

// isentropicPressureRatio 由马赫数反算总静压比（与解析公式互为逆运算）
func isentropicPressureRatio(mach float64) float64 {
	return math.Pow(1+(AirHeatCapacityRatio-1)/2*mach*mach, AirHeatCapacityRatio/(AirHeatCapacityRatio-1))
}

func TestPitotCalculator_LowSpeedIncompressible(t *testing.T) {
	calc := NewPitotCalculator()
	density := testPAtm / (AirGasConstant * testStaticTempK())
	wantVelocity := 40.0
	q := 0.5 * density * wantVelocity * wantVelocity

	result := calc.Calculate(types.PitotRawData{
		Pt: q, Ps: 0, PAtm: testPAtm, TAtm: testTAtm,
	})

	if !result.Valid {
		t.Fatalf("结果应有效, got error: %s", result.ErrorMsg)
	}
	if result.Compressible {
		t.Fatal("Ma<0.3 应使用不可压缩公式")
	}
	if math.Abs(result.VelocityProbe-wantVelocity) > 1e-9 {
		t.Fatalf("V 期望 %.9f, got %.9f", wantVelocity, result.VelocityProbe)
	}
	if math.Abs(result.Density-density) > 1e-9 {
		t.Fatalf("密度期望 %.9f, got %.9f", density, result.Density)
	}
	if math.Abs(result.DynamicPressure-q) > 1e-9 {
		t.Fatalf("动压期望 %.9f, got %.9f", q, result.DynamicPressure)
	}
	// 不可压缩时总静压差与 1/2ρV² 相等
	if math.Abs(result.ImpactPressure-q) > 1e-9 {
		t.Fatalf("冲击压期望 %.9f, got %.9f", q, result.ImpactPressure)
	}
	// 不可压缩分支的 Ma 由 V/c 得到，保证界面 Ma 与 V 自洽
	wantMach := wantVelocity / testSoundSpeed()
	if math.Abs(result.MachProbe-wantMach) > 1e-9 {
		t.Fatalf("Ma 期望 %.9f, got %.9f", wantMach, result.MachProbe)
	}
	if result.MachProbe >= LowSpeedMachThreshold {
		t.Fatalf("示例流速应落在低速区, got Ma=%.4f", result.MachProbe)
	}
}

func TestPitotCalculator_CompressibleFlow(t *testing.T) {
	calc := NewPitotCalculator()
	wantMach := 0.6
	ptAbs := testPAtm * isentropicPressureRatio(wantMach)

	result := calc.Calculate(types.PitotRawData{
		Pt: ptAbs - testPAtm, Ps: 0, PAtm: testPAtm, TAtm: testTAtm,
	})

	if !result.Valid {
		t.Fatalf("结果应有效, got error: %s", result.ErrorMsg)
	}
	if !result.Compressible {
		t.Fatal("Ma≥0.3 应使用可压缩公式")
	}
	if math.Abs(result.MachProbe-wantMach) > 1e-9 {
		t.Fatalf("Ma 期望 %.9f, got %.9f", wantMach, result.MachProbe)
	}
	wantVelocity := wantMach * testSoundSpeed()
	if math.Abs(result.VelocityProbe-wantVelocity) > 1e-9 {
		t.Fatalf("V 期望 %.9f, got %.9f", wantVelocity, result.VelocityProbe)
	}
	wantDensity := testPAtm / (AirGasConstant * testStaticTempK())
	wantDynamic := 0.5 * wantDensity * wantVelocity * wantVelocity
	if math.Abs(result.DynamicPressure-wantDynamic) > 1e-9 {
		t.Fatalf("动压期望 %.9f（1/2ρV²）, got %.9f", wantDynamic, result.DynamicPressure)
	}
	wantImpact := ptAbs - testPAtm
	if math.Abs(result.ImpactPressure-wantImpact) > 1e-9 {
		t.Fatalf("冲击压期望 %.9f, got %.9f", wantImpact, result.ImpactPressure)
	}
	// 可压缩时冲击压明显大于 1/2ρV²，二者必须分开保存
	if math.Abs(result.ImpactPressure-result.DynamicPressure) < 1 {
		t.Fatalf("Ma=0.6 时冲击压应大于动压: impact=%.3f q=%.3f", result.ImpactPressure, result.DynamicPressure)
	}
}

func TestPitotCalculator_MachThreshold(t *testing.T) {
	calc := NewPitotCalculator()

	cases := []struct {
		name         string
		mach         float64
		compressible bool
	}{
		{name: "略低于阈值", mach: 0.29, compressible: false},
		{name: "略高于阈值", mach: 0.31, compressible: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			ptAbs := testPAtm * isentropicPressureRatio(tt.mach)
			result := calc.Calculate(types.PitotRawData{
				Pt: ptAbs - testPAtm, Ps: 0, PAtm: testPAtm, TAtm: testTAtm,
			})
			if !result.Valid {
				t.Fatalf("结果应有效, got error: %s", result.ErrorMsg)
			}
			if result.Compressible != tt.compressible {
				t.Fatalf("Ma=%.2f 期望 compressible=%v, got %v", tt.mach, tt.compressible, result.Compressible)
			}
			if tt.compressible && math.Abs(result.MachProbe-tt.mach) > 1e-9 {
				t.Fatalf("可压缩分支 Ma 期望 %.6f, got %.6f", tt.mach, result.MachProbe)
			}
		})
	}
}

func TestPitotCalculator_ZeroFlow(t *testing.T) {
	calc := NewPitotCalculator()
	result := calc.Calculate(types.PitotRawData{Pt: 0, Ps: 0, PAtm: testPAtm, TAtm: testTAtm})

	if !result.Valid {
		t.Fatalf("零速气流应为有效结果, got error: %s", result.ErrorMsg)
	}
	if result.VelocityProbe != 0 || result.MachProbe != 0 {
		t.Fatalf("零速时 V/Ma 应为 0, got V=%.6f Ma=%.6f", result.VelocityProbe, result.MachProbe)
	}
	if result.DynamicPressure != 0 {
		t.Fatalf("零速时动压应为 0, got %.6f", result.DynamicPressure)
	}
}

func TestPitotCalculator_NegativeGaugeStaticPressure(t *testing.T) {
	calc := NewPitotCalculator()
	// 静压孔为负表压（吸力），绝对静压仍大于 0，应能正常解析
	result := calc.Calculate(types.PitotRawData{Pt: 500, Ps: -5000, PAtm: testPAtm, TAtm: testTAtm})
	if !result.Valid {
		t.Fatalf("负表压但绝对静压为正应有效, got error: %s", result.ErrorMsg)
	}
	if math.Abs(result.PsAbs-(testPAtm-5000)) > 1e-9 {
		t.Fatalf("绝对静压期望 %.2f, got %.2f", testPAtm-5000, result.PsAbs)
	}
	if result.VelocityProbe <= 0 {
		t.Fatalf("流速应大于 0, got %.6f", result.VelocityProbe)
	}
}

func TestPitotCalculator_InvalidInputs(t *testing.T) {
	calc := NewPitotCalculator()
	tests := []struct {
		name    string
		raw     types.PitotRawData
		wantMsg string
	}{
		{
			name:    "大气压为零",
			raw:     types.PitotRawData{Pt: 100, Ps: 0, PAtm: 0, TAtm: 20},
			wantMsg: "大气压",
		},
		{
			name:    "大气压为负",
			raw:     types.PitotRawData{Pt: 100, Ps: 0, PAtm: -1, TAtm: 20},
			wantMsg: "大气压",
		},
		{
			name:    "静温低于绝对零度",
			raw:     types.PitotRawData{Pt: 100, Ps: 0, PAtm: testPAtm, TAtm: -300},
			wantMsg: "静温",
		},
		{
			name:    "绝对静压为负",
			raw:     types.PitotRawData{Pt: 100, Ps: -testPAtm - 1, PAtm: testPAtm, TAtm: 20},
			wantMsg: "绝对静压",
		},
		{
			name:    "总压低于静压",
			raw:     types.PitotRawData{Pt: -100, Ps: 0, PAtm: testPAtm, TAtm: 20},
			wantMsg: "总压低于静压",
		},
		{
			name:    "NaN 输入",
			raw:     types.PitotRawData{Pt: math.NaN(), Ps: 0, PAtm: testPAtm, TAtm: 20},
			wantMsg: "非有限值",
		},
		{
			name:    "Inf 输入",
			raw:     types.PitotRawData{Pt: math.Inf(1), Ps: 0, PAtm: testPAtm, TAtm: 20},
			wantMsg: "非有限值",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := calc.Calculate(tt.raw)
			if result.Valid {
				t.Fatal("非法输入应返回无效结果")
			}
			if !strings.Contains(result.ErrorMsg, tt.wantMsg) {
				t.Fatalf("错误信息应包含 %q, got %q", tt.wantMsg, result.ErrorMsg)
			}
			if result.VelocityProbe != 0 || result.MachProbe != 0 {
				t.Fatalf("无效结果 V/Ma 应为 0, got V=%.6f Ma=%.6f", result.VelocityProbe, result.MachProbe)
			}
		})
	}
}

func TestFormatPitotMethod(t *testing.T) {
	if got := FormatPitotMethod(true); got != "可压缩" {
		t.Fatalf("可压缩标记错误: %s", got)
	}
	if got := FormatPitotMethod(false); got != "不可压缩" {
		t.Fatalf("不可压缩标记错误: %s", got)
	}
}
