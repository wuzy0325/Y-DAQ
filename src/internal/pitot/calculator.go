package pitot

import (
	"math"

	"yx-daq/internal/types"
)

// ==================== 皮托管流速解析 ====================
//
// 物理约定（与五孔移位测试一致）：
//   - Pt/Ps 采集通道为表压（相对当地大气压），解析时叠加 PAtm 得到绝对压力
//   - PAtm 为绝对大气压（Pa），TAtm 为气流静温（℃）
//
// 计算口径：
//   - Ma < 0.3：低速不可压缩，ρ = Ps_abs/(R·Ts)，V = √(2(Pt−Ps)/ρ)
//   - Ma ≥ 0.3：可压缩等熵关系，Pt/Ps = (1+(γ−1)/2·Ma²)^(γ/(γ−1))，V = Ma·√(γRTs)
//
// 先由总静压比算出等熵马赫数用于选择公式分支；低速分支的 Ma 取 V/c，
// 保证界面展示的 Ma 与 V 出自同一套不可压缩假设。

const (
	// AirGasConstant 空气气体常数 R（J/(kg·K)）
	AirGasConstant = 287.0
	// AirHeatCapacityRatio 空气比热比 γ（常温）
	AirHeatCapacityRatio = 1.4
	// CelsiusToKelvin 摄氏温度转开尔文温度的偏移量
	CelsiusToKelvin = 273.15
	// LowSpeedMachThreshold 低速不可压缩/可压缩公式分界马赫数
	LowSpeedMachThreshold = 0.3
)

// PitotCalculator 皮托管流速解析器（无状态，可并发调用）
type PitotCalculator struct{}

// NewPitotCalculator 创建皮托管流速解析器
func NewPitotCalculator() *PitotCalculator {
	return &PitotCalculator{}
}

// Calculate 根据皮托管原始压力/温度计算流速与气动参数
// 输入通道压力按 Pa 解释；无效输入返回 Valid=false 并给出中文原因，不返回 error
// （实时监控需要持续输出，不应因单帧异常中断测试）。
func (c *PitotCalculator) Calculate(raw types.PitotRawData) types.PitotInterpolationResult {
	result := types.PitotInterpolationResult{
		PtProbe: raw.Pt,
		PsProbe: raw.Ps,
	}
	if !isFinite(raw.Pt) || !isFinite(raw.Ps) || !isFinite(raw.PAtm) || !isFinite(raw.TAtm) {
		return invalidPitotResult(result, "输入数据含非有限值")
	}

	// 绝对压力 = 表压 + 当地大气压；大气压是皮托管换算的必要基准
	if raw.PAtm <= 0 {
		return invalidPitotResult(result, "大气压 P∞ 必须大于 0")
	}
	staticTempK := raw.TAtm + CelsiusToKelvin
	if staticTempK <= 0 {
		return invalidPitotResult(result, "气流静温必须高于 -273.15℃")
	}

	result.PtAbs = raw.Pt + raw.PAtm
	result.PsAbs = raw.Ps + raw.PAtm
	if result.PsAbs <= 0 {
		return invalidPitotResult(result, "绝对静压 Ps 必须大于 0")
	}

	impact := result.PtAbs - result.PsAbs
	result.ImpactPressure = impact
	result.SATProbe = staticTempK
	result.SoundSpeed = math.Sqrt(AirHeatCapacityRatio * AirGasConstant * staticTempK)

	density := result.PsAbs / (AirGasConstant * staticTempK)
	if !isFinite(density) || density <= 0 {
		return invalidPitotResult(result, "气流密度计算异常")
	}
	result.Density = density

	if impact < 0 {
		return invalidPitotResult(result, "总压低于静压，总静压差为负")
	}
	if impact == 0 {
		// 零速气流（如风洞启动前）：V=0、Ma=0、q=0 属有效结果
		result.Valid = true
		return result
	}

	// 等熵总静压比 → 马赫数（用于选择公式分支）
	pressureRatio := result.PtAbs / result.PsAbs
	machIsentropic := math.Sqrt(2 / (AirHeatCapacityRatio - 1) * (math.Pow(pressureRatio, (AirHeatCapacityRatio-1)/AirHeatCapacityRatio) - 1))
	if !isFinite(machIsentropic) || machIsentropic < 0 {
		return invalidPitotResult(result, "总静压比异常，无法解析马赫数")
	}

	if machIsentropic < LowSpeedMachThreshold {
		// 低速不可压缩：V = √(2·(Pt-Ps)/ρ)
		velocity := math.Sqrt(2 * impact / density)
		if !isFinite(velocity) {
			return invalidPitotResult(result, "流速计算异常")
		}
		result.VelocityProbe = velocity
		result.MachProbe = velocity / result.SoundSpeed
		result.Compressible = false
	} else {
		// 可压缩等熵：V = Ma·c
		result.MachProbe = machIsentropic
		result.VelocityProbe = machIsentropic * result.SoundSpeed
		result.Compressible = true
	}

	// 真实动压 q = 1/2ρV²；可压缩时与总静压差（冲击压）不相等
	result.DynamicPressure = 0.5 * result.Density * result.VelocityProbe * result.VelocityProbe
	result.Valid = true
	return result
}

// invalidPitotResult 标记结果为无效并写入原因（保留已解析的压力/温度供界面排查）
func invalidPitotResult(result types.PitotInterpolationResult, msg string) types.PitotInterpolationResult {
	result.Valid = false
	result.ErrorMsg = msg
	result.MachProbe = 0
	result.VelocityProbe = 0
	result.DynamicPressure = 0
	return result
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// FormatPitotMethod 返回计算模式的中文描述（供日志/CSV 复用）
func FormatPitotMethod(compressible bool) string {
	if compressible {
		return "可压缩"
	}
	return "不可压缩"
}
