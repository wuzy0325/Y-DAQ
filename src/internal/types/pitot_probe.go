package types

import "fmt"

// ==================== 皮托管通道角色 ====================

// PitotChannelRole 皮托管通道语义角色
type PitotChannelRole string

const (
	RolePitot_Pt PitotChannelRole = "pitot.pt" // 总压（皮托管全压孔）
	RolePitot_Ps PitotChannelRole = "pitot.ps" // 静压（静压孔）
)

// PitotProbeChannelConfig 皮托管通道配置（每通道独立选采集设备）
type PitotProbeChannelConfig struct {
	Name     string           `json:"name"`
	Role     PitotChannelRole `json:"role"`
	DeviceID string           `json:"deviceId"`
	Channel  int              `json:"channel"`
	Enabled  bool             `json:"enabled"`
}

// ==================== 皮托管运动轴映射 ====================

// PitotMotionAxisMapping 皮托管运动轴映射（每轴独立选位移机构）
type PitotMotionAxisMapping struct {
	ControllerID string   `json:"controllerId"` // 位移机构ID
	Axis         AxisName `json:"axis"`         // 轴名（X/Y/Z/U）
}

// ==================== 皮托管大气数据源 ====================

// PitotAtmSourceMode 大气压/气流温度数据源模式
type PitotAtmSourceMode string

const (
	// PitotSourceDevice 设备读取（压力扫描阀上的大气压/大气温度通道，或温度扫描阀的通道）
	PitotSourceDevice PitotAtmSourceMode = "device"
	// PitotSourceManual 手动写入固定值
	PitotSourceManual PitotAtmSourceMode = "manual"
)

// PitotAtmSource 大气压/气流温度数据源（每探针独立配置）
type PitotAtmSource struct {
	Mode        PitotAtmSourceMode `json:"mode"`        // device=设备读取 / manual=手动写入
	DeviceID    string             `json:"deviceId"`    // Mode=device 时有效
	Channel     int                `json:"channel"`     // Mode=device 时有效
	ManualValue float64            `json:"manualValue"` // Mode=manual 时有效
}

// validate 校验数据源配置（name 用于错误信息，如"大气压"/"气流温度"）
// Mode 为空视为 device（兼容旧配置缺省值）
func (s PitotAtmSource) validate(name string) error {
	switch s.Mode {
	case PitotSourceManual:
		return nil
	case PitotSourceDevice, "":
		if s.DeviceID == "" {
			return fmt.Errorf("%s数据源未选择采集设备", name)
		}
		if s.Channel < 0 {
			return fmt.Errorf("%s数据源通道号必须≥0", name)
		}
		return nil
	default:
		return fmt.Errorf("%s数据源模式无效: %s", name, s.Mode)
	}
}

// ==================== 皮托管探针配置 ====================

// PitotProbeConfig 单根皮托管配置
type PitotProbeConfig struct {
	ProbeID       string                    `json:"probeId"`       // probe1..probeN (N≤MaxPitotProbes，前端动态增删，复用最小未用序号)
	Enabled       bool                      `json:"enabled"`       // 是否启用（配几根跑几根）
	ProbeChannels []PitotProbeChannelConfig `json:"probeChannels"` // Pt/Ps 各自数据源
	MotionX       PitotMotionAxisMapping    `json:"motionX"`       // X 方向：位移机构 + 轴号
	MotionY       PitotMotionAxisMapping    `json:"motionY"`       // Y 方向：位移机构 + 轴号
	PAtmSource    PitotAtmSource            `json:"pAtmSource"`    // 大气压 P∞：设备读取或手动写入
	TAtmSource    PitotAtmSource            `json:"tAtmSource"`    // 气流温度 T∞：设备读取或手动写入
}
