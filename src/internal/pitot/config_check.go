package pitot

import (
	"fmt"

	"yx-daq/internal/types"
)

// CheckMotionConflict 检查皮托管配置中各探针位移机构轴是否冲突
// （同一控制器的同一轴不能被多个探针同时使用）
func CheckMotionConflict(config types.PitotTraversalConfig) error {
	// 共用轴位模式：所有启用探针统一使用 SharedMotionX/Y（同一物理轴被多探针共用是预期行为），
	// 不在此做物理轴冲突检查（归一化与物理轴去重由测试流程 ApplySharedMotion/motion_coordinator 处理）
	if config.SharedMotion {
		return nil
	}
	axisMap := make(map[string]string) // key: "controllerID:axis" -> probeID
	for _, probe := range config.Probes {
		if !probe.Enabled {
			continue
		}
		xKey := probe.MotionX.ControllerID + ":" + string(probe.MotionX.Axis)
		if owner, exists := axisMap[xKey]; exists {
			return fmt.Errorf("位移机构 %s 的 %s 轴同时被探针 %s 和 %s 使用",
				probe.MotionX.ControllerID, probe.MotionX.Axis, owner, probe.ProbeID)
		}
		axisMap[xKey] = probe.ProbeID
		yKey := probe.MotionY.ControllerID + ":" + string(probe.MotionY.Axis)
		if owner, exists := axisMap[yKey]; exists {
			return fmt.Errorf("位移机构 %s 的 %s 轴同时被探针 %s 和 %s 使用",
				probe.MotionY.ControllerID, probe.MotionY.Axis, owner, probe.ProbeID)
		}
		axisMap[yKey] = probe.ProbeID
	}
	return nil
}

// CheckDeviceChannelOverlap 检查皮托管配置中同一采集设备通道是否冲突。
// 返回冲突警告文案；无冲突返回空串（仅警告不拦截启动）。
func CheckDeviceChannelOverlap(config types.PitotTraversalConfig) string {
	chMap := make(map[string]string)
	registerAtmChannel := func(role, name string, src types.PitotAtmSource) string {
		if src.Mode == types.PitotSourceManual || src.DeviceID == "" {
			return "" // 手动模式或未配置设备，不占用通道
		}
		key := fmt.Sprintf("%s:%d", src.DeviceID, src.Channel)
		if existing, exists := chMap[key]; exists && existing != role {
			return fmt.Sprintf("警告: 采集设备 %s 的通道 %d 同时被映射为 %s 和 %s，数据冲突",
				src.DeviceID, src.Channel, existing, name)
		}
		chMap[key] = role
		return ""
	}

	for _, probe := range config.Probes {
		if !probe.Enabled {
			continue
		}
		for _, ch := range probe.ProbeChannels {
			if !ch.Enabled {
				continue
			}
			key := fmt.Sprintf("%s:%d", ch.DeviceID, ch.Channel)
			if existing, exists := chMap[key]; exists && existing != string(ch.Role) {
				return fmt.Sprintf("警告: 采集设备 %s 的通道 %d 同时被映射为 %s 和 %s，数据冲突",
					ch.DeviceID, ch.Channel, existing, string(ch.Role))
			}
			chMap[key] = string(ch.Role)
		}
		pRole := probe.ProbeID + "/PAtm"
		tRole := probe.ProbeID + "/TAtm"
		if msg := registerAtmChannel(pRole, "大气压", probe.PAtmSource); msg != "" {
			return msg
		}
		if msg := registerAtmChannel(tRole, "气流温度", probe.TAtmSource); msg != "" {
			return msg
		}
	}
	return ""
}
