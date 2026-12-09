package types

import "fmt"

// MaxPitotProbes 皮托管测试最大启用探针数（后端校验上限，前端 MAX_PROBES 与此保持一致）
const MaxPitotProbes = 8

// 皮托管数据保存模式：每个点位多次采样后如何落盘
const (
	// PitotDataModeAverage 默认：3σ 滤波平均后每点位保存一个数据点
	PitotDataModeAverage = "average"
	// PitotDataModeRaw 保存每个原始采样帧（不平均）及其解析结果
	PitotDataModeRaw = "raw"
)

// ==================== 皮托管测试配置 ====================

// PitotTraversalConfig 皮托管移位测试配置（全局配置，含 1-MaxPitotProbes 根探针）
// 采样节奏由设备推帧驱动（无采样间隔配置）：采集设备每发来一帧新数据即采样一次
type PitotTraversalConfig struct {
	Name            string          `json:"name"`
	Layout          TraversalLayout `json:"layout"`          // 布点（复用三孔 TraversalLayout）
	DwellTimeMs     int             `json:"dwellTimeMs"`     // 驻留时间（所有探针共用）
	SamplesPerPoint int             `json:"samplesPerPoint"` // 采样次数（所有探针共用）
	MotionTimeoutMs int             `json:"motionTimeoutMs"` // 运动等待超时（所有探针共用）
	// 数据保存模式：空/"average" 为默认（3σ 滤波平均后每点位一个数据点）；
	// "raw" 时保存每个原始采样帧及其解析结果（每个点位多个数据点）
	DataMode string `json:"dataMode,omitempty"`
	// 共用轴位：true 时所有启用探针统一使用 SharedMotionX/Y（多探针装在同一位移机构场景），
	// 各探针独立 MotionX/MotionY 被忽略（配置保留，切回独立模式时仍可用）
	SharedMotion  bool                   `json:"sharedMotion"`
	SharedMotionX PitotMotionAxisMapping `json:"sharedMotionX"`
	SharedMotionY PitotMotionAxisMapping `json:"sharedMotionY"`
	// 1-8 根探针（配几根跑几根）
	Probes       []PitotProbeConfig `json:"probes"`
	SavePath     string             `json:"savePath"`
	SaveFileName string             `json:"saveFileName"`
}

// ApplySharedMotion 返回应用共用轴位后的配置副本
// SharedMotion=true 时，启用探针的 MotionX/MotionY 被 SharedMotionX/Y 覆盖；
// 浅拷贝 Probes 切片，不修改原配置（各探针独立轴位保留，切回独立模式时仍可用）
// SharedMotion=false 时原样返回
func (c PitotTraversalConfig) ApplySharedMotion() PitotTraversalConfig {
	if !c.SharedMotion {
		return c
	}
	probes := make([]PitotProbeConfig, len(c.Probes))
	copy(probes, c.Probes)
	for i := range probes {
		if probes[i].Enabled {
			probes[i].MotionX = c.SharedMotionX
			probes[i].MotionY = c.SharedMotionY
		}
	}
	c.Probes = probes
	return c
}

// Validate 验证皮托管移位测试配置
// 共用轴位模式：先校验全局轴位非空（直线布点只走单轴，Y 方向不校验，与UI隐藏Y选择器一致），
// 归一化到各探针副本后走通用校验（不修改原配置）
func (c *PitotTraversalConfig) Validate() error {
	// 数据模式归一化：仅 "raw" 为原始数据模式，其余（空/未知/旧值）一律视为默认平均模式，
	// 避免被篡改或历史遗留的值在运行时被静默误解。
	if c.DataMode != PitotDataModeRaw {
		c.DataMode = PitotDataModeAverage
	}
	if c.SharedMotion {
		if c.SharedMotionX.ControllerID == "" || c.SharedMotionX.Axis == "" {
			return fmt.Errorf("共用轴位的X方向未选择位移机构或轴号")
		}
		if c.Layout.Pattern != TraversalPatternLine {
			if c.SharedMotionY.ControllerID == "" || c.SharedMotionY.Axis == "" {
				return fmt.Errorf("共用轴位的Y方向未选择位移机构或轴号")
			}
		}
		return c.ApplySharedMotion().validate()
	}
	return c.validate()
}

// validate 通用配置校验（探针轴位等字段已被调用方归一化；只读，值接收者）
func (c PitotTraversalConfig) validate() error {
	if c.Name == "" {
		return fmt.Errorf("测试名称不能为空")
	}

	// 采样参数验证（所有探针共用）
	if c.SamplesPerPoint < 1 {
		return fmt.Errorf("每点位采样数必须≥1")
	}
	if c.DwellTimeMs < 100 {
		return fmt.Errorf("驻留时间必须≥100ms")
	}
	if c.MotionTimeoutMs < 1000 {
		return fmt.Errorf("运动超时时间必须≥1000ms")
	}

	if len(c.Probes) == 0 {
		return fmt.Errorf("必须配置至少1根探针")
	}

	enabledCount := 0
	probeIDs := make(map[string]bool)
	for i := range c.Probes {
		p := &c.Probes[i]
		if !p.Enabled {
			continue
		}
		enabledCount++
		if enabledCount > MaxPitotProbes {
			return fmt.Errorf("最多启用%d根探针", MaxPitotProbes)
		}
		if err := validatePitotProbe(p, i, probeIDs, c.Layout.Pattern); err != nil {
			return err
		}
	}
	if enabledCount == 0 {
		return fmt.Errorf("必须启用至少1根探针")
	}

	if err := validatePitotLayout(c.Layout, c.Probes); err != nil {
		return err
	}

	if c.SavePath == "" {
		return fmt.Errorf("保存路径不能为空")
	}
	if c.SaveFileName == "" {
		return fmt.Errorf("保存文件名不能为空")
	}

	return nil
}

// validatePitotProbe 校验单根启用探针的 ID、通道、大气数据源与运动轴
func validatePitotProbe(p *PitotProbeConfig, index int, probeIDs map[string]bool, pattern TraversalPattern) error {
	if p.ProbeID == "" {
		return fmt.Errorf("探针%d的ProbeID不能为空", index+1)
	}
	if probeIDs[p.ProbeID] {
		return fmt.Errorf("探针ProbeID重复: %s", p.ProbeID)
	}
	probeIDs[p.ProbeID] = true

	if err := validatePitotChannels(p); err != nil {
		return err
	}
	if err := validatePitotAtmSources(p); err != nil {
		return err
	}
	return validatePitotMotionAxes(p, pattern)
}

// validatePitotChannels 校验 Pt/Ps 通道配置
func validatePitotChannels(p *PitotProbeConfig) error {
	if len(p.ProbeChannels) == 0 {
		return fmt.Errorf("探针%s必须配置通道", p.ProbeID)
	}
	channelRoles := make(map[PitotChannelRole]bool)
	for _, ch := range p.ProbeChannels {
		if ch.Channel < 0 {
			return fmt.Errorf("探针%s的通道号必须≥0", p.ProbeID)
		}
		if ch.DeviceID == "" {
			return fmt.Errorf("探针%s的通道%s未选择采集设备", p.ProbeID, ch.Role)
		}
		if !ch.Enabled {
			continue
		}
		if channelRoles[ch.Role] {
			return fmt.Errorf("探针%s的角色重复: %s", p.ProbeID, ch.Role)
		}
		channelRoles[ch.Role] = true
	}
	for _, role := range []PitotChannelRole{RolePitot_Pt, RolePitot_Ps} {
		if !channelRoles[role] {
			return fmt.Errorf("探针%s必须启用%s通道", p.ProbeID, role)
		}
	}
	return nil
}

// validatePitotAtmSources 校验大气压/气流温度数据源（设备读取须选设备，手动写入须为物理有效值）
func validatePitotAtmSources(p *PitotProbeConfig) error {
	if err := p.PAtmSource.validate("大气压"); err != nil {
		return fmt.Errorf("探针%s的%w", p.ProbeID, err)
	}
	if p.PAtmSource.Mode == PitotSourceManual && p.PAtmSource.ManualValue <= 0 {
		return fmt.Errorf("探针%s的手动大气压必须大于0 Pa", p.ProbeID)
	}
	if err := p.TAtmSource.validate("气流温度"); err != nil {
		return fmt.Errorf("探针%s的%w", p.ProbeID, err)
	}
	if p.TAtmSource.Mode == PitotSourceManual && p.TAtmSource.ManualValue+273.15 <= 0 {
		return fmt.Errorf("探针%s的手动气流温度必须高于-273.15℃", p.ProbeID)
	}
	return nil
}

// validatePitotMotionAxes 校验运动轴配置
// 直线布点只走 X 单轴（buildMoveTasks 跳过 Y），Y 不校验（与UI直线模式隐藏Y选择器一致）
func validatePitotMotionAxes(p *PitotProbeConfig, pattern TraversalPattern) error {
	if p.MotionX.ControllerID == "" {
		return fmt.Errorf("探针%s的X方向未选择位移机构", p.ProbeID)
	}
	if p.MotionX.Axis == "" {
		return fmt.Errorf("探针%s的X方向轴号不能为空", p.ProbeID)
	}
	if pattern == TraversalPatternLine {
		return nil
	}
	if p.MotionY.ControllerID == "" {
		return fmt.Errorf("探针%s的Y方向未选择位移机构", p.ProbeID)
	}
	if p.MotionY.Axis == "" {
		return fmt.Errorf("探针%s的Y方向轴号不能为空", p.ProbeID)
	}
	return nil
}

// validatePitotLayout 校验布点配置与轴映射冲突
func validatePitotLayout(layout TraversalLayout, probes []PitotProbeConfig) error {
	switch layout.Pattern {
	case TraversalPatternLine:
		if layout.Line == nil {
			return fmt.Errorf("直线布点需要Line配置")
		}
		if layout.Line.Step <= 0 {
			return fmt.Errorf("直线布点Step必须>0")
		}
	case TraversalPatternRectangle:
		if layout.Rectangle == nil {
			return fmt.Errorf("矩形布点需要Rectangle配置")
		}
		if layout.Rectangle.XMin > layout.Rectangle.XMax {
			return fmt.Errorf("XMin必须≤XMax")
		}
		if layout.Rectangle.YMin > layout.Rectangle.YMax {
			return fmt.Errorf("YMin必须≤YMax")
		}
		// 矩形模式：每根启用探针 MotionX/MotionY 不能指向同一根物理轴
		for _, p := range probes {
			if p.Enabled && p.MotionX.ControllerID == p.MotionY.ControllerID && p.MotionX.Axis == p.MotionY.Axis {
				return fmt.Errorf("探针%s的X/Y方向不能指向同一根物理轴", p.ProbeID)
			}
		}
	case TraversalPatternCustom:
		if len(layout.CustomPoints) == 0 {
			return fmt.Errorf("自定义布点需要至少1个点位")
		}
	case TraversalPatternFan:
		if layout.Fan == nil {
			return fmt.Errorf("扇形布点需要Fan配置")
		}
		if len(layout.Fan.RSteps) == 0 {
			return fmt.Errorf("扇形布点R方向步进不能为空")
		}
		if len(layout.Fan.ThetaSteps) == 0 {
			return fmt.Errorf("扇形布点θ方向步进不能为空")
		}
	default:
		return fmt.Errorf("不支持的布点模式: %s", layout.Pattern)
	}
	return nil
}
