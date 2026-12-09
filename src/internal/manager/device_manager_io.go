package manager

import (
	"fmt"

	"golang.org/x/exp/slog"

	"yx-daq/internal/types"
)

// StartAcquisition 启动采集
func (m *DeviceManager) StartAcquisition(id string, periodMs int) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}
	return drv.StartAcquisition(periodMs)
}

// StopAcquisition 停止采集
func (m *DeviceManager) StopAcquisition(id string) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}
	return drv.StopAcquisition()
}

// StartAcquisitionAll 批量启动采集（使用各设备配置的periodMs）
func (m *DeviceManager) StartAcquisitionAll() int {
	m.RLock()
	type instanceInfo struct {
		id       string
		drv      DeviceDriver
		periodMs int
	}
	items := make([]instanceInfo, 0, len(m.instances))
	for id, drv := range m.instances {
		periodMs := 50
		if p, ok := m.profiles[id]; ok && p.PeriodMs > 0 {
			periodMs = p.PeriodMs
		}
		items = append(items, instanceInfo{id, drv, periodMs})
	}
	m.RUnlock()

	count := 0
	for _, item := range items {
		if err := item.drv.StartAcquisition(item.periodMs); err != nil {
			slog.Error("start acquisition failed", "id", item.id, "err", err)
		} else {
			count++
		}
	}
	return count
}

// StopAcquisitionAll 批量停止采集
func (m *DeviceManager) StopAcquisitionAll() {
	m.RLock()
	instances := make(map[string]DeviceDriver, len(m.instances))
	for id, drv := range m.instances {
		instances[id] = drv
	}
	m.RUnlock()

	for id, drv := range instances {
		if err := drv.StopAcquisition(); err != nil {
			slog.Error("stop acquisition failed", "id", id, "err", err)
		}
	}
}

// SetUnit 设置设备压力单位（写入硬件）
func (m *DeviceManager) SetUnit(id string, unit string) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}

	if err := m.ensureConfigMutable(id, drv); err != nil {
		return err
	}

	setter, ok := drv.(UnitSetter)
	if !ok {
		return fmt.Errorf("device does not support SetUnit: %s", id)
	}

	if err := setter.SetUnit(unit); err != nil {
		return err
	}

	m.Lock()
	if profile, exists := m.profiles[id]; exists {
		for i := range profile.Channels {
			if profile.Channels[i].Index < profile.Type.PressureChannelCount() {
				profile.Channels[i].Unit = unit
			}
		}
		m.profiles[id] = profile
	}
	m.Unlock()
	m.saveProfilesWithLog("device")

	return nil
}

// SetThermocoupleType 设置设备热电偶类型（全通道批量设置，写入硬件）
func (m *DeviceManager) SetThermocoupleType(id string, tcTypes string) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}

	if err := m.ensureConfigMutable(id, drv); err != nil {
		return err
	}

	setter, ok := drv.(ThermocoupleTypeSetter)
	if !ok {
		return fmt.Errorf("device does not support SetThermocoupleType: %s", id)
	}

	if err := setter.SetThermocoupleType(tcTypes); err != nil {
		return err
	}

	m.Lock()
	if profile, exists := m.profiles[id]; exists {
		if len(tcTypes) == 16 {
			runes := []rune(tcTypes)
			for i := range profile.Channels {
				if i < 16 {
					profile.Channels[i].ThermocoupleType = string(runes[i])
				}
			}
		}
		m.profiles[id] = profile
	}
	m.Unlock()
	m.saveProfilesWithLog("device")

	return nil
}

// SetSingleThermocoupleType 设置单个通道的热电偶类型（写入硬件）
func (m *DeviceManager) SetSingleThermocoupleType(id string, channelIndex int, tcType string) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}

	if err := m.ensureConfigMutable(id, drv); err != nil {
		return err
	}

	setter, ok := drv.(ThermocoupleTypeSetter)
	if !ok {
		return fmt.Errorf("device does not support SetThermocoupleType: %s", id)
	}

	if err := setter.SetSingleThermocoupleType(channelIndex, tcType); err != nil {
		return err
	}

	m.Lock()
	if profile, exists := m.profiles[id]; exists {
		for i := range profile.Channels {
			if profile.Channels[i].Index == channelIndex {
				profile.Channels[i].ThermocoupleType = tcType
				break
			}
		}
		m.profiles[id] = profile
	}
	m.Unlock()
	m.saveProfilesWithLog("device")

	return nil
}

// ReadValveState 读取设备校准阀位（每次从设备读取，不持久化）
func (m *DeviceManager) ReadValveState(id string) (types.ValveState, error) {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return types.ValveStateUnknown, fmt.Errorf("device not connected: %s", id)
	}

	ctrl, ok := drv.(ValveController)
	if !ok {
		return types.ValveStateUnknown, fmt.Errorf("device does not support valve control: %s", id)
	}
	return ctrl.ReadValveState()
}

// SetValveState 切换设备校准阀位。
func (m *DeviceManager) SetValveState(id string, state types.ValveState) error {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return fmt.Errorf("device not connected: %s", id)
	}

	if drv.IsAcquiring() {
		return fmt.Errorf("采集进行中，不允许切换阀位")
	}

	ctrl, ok := drv.(ValveController)
	if !ok {
		return fmt.Errorf("device does not support valve control: %s", id)
	}
	return ctrl.SetValveState(state)
}

// ensureConfigMutable 校验设备当前未在采集中。
// 采集过程中禁止修改配置（单位/热电偶类型/温度源/通道编辑/删除等），避免在途数据帧岔错，
// 与校零/温度校准（天然在采集中进行，豁免）、阀位切换、采样频率的采集保护保持一致。
// 错误附设备名，便于用户在多设备场景定位是哪台设备被拦截。
func (m *DeviceManager) ensureConfigMutable(id string, drv DeviceDriver) error {
	// drv 为 nil 表示设备未连接（instances 中无实例），无采集态概念，视为可修改
	if drv == nil || !drv.IsAcquiring() {
		return nil
	}
	m.RLock()
	name := id
	if p, ok := m.profiles[id]; ok && p.Name != "" {
		name = p.Name
	}
	m.RUnlock()
	return fmt.Errorf("设备「%s」采集进行中，不允许修改配置", name)
}

// SetTempSource 设置 EA2508A 温度通道传感器来源（@16 命令，写入硬件并持久化）。
// 未连接时仅持久化，连接后由驱动自动下发。
func (m *DeviceManager) SetTempSource(id string, source string) error {
	if _, ok := types.TempSource(source).CmdCode(); !ok {
		return fmt.Errorf("不支持的温度源: %s（支持: internal/thermocouple/pt100）", source)
	}

	m.RLock()
	profile, exists := m.profiles[id]
	drv, connected := m.instances[id]
	m.RUnlock()
	if !exists {
		return fmt.Errorf("device profile not found: %s", id)
	}
	if profile.Type != types.DeviceTypeEA2508A {
		return fmt.Errorf("设备不支持温度源配置: %s（仅 EA2508A）", id)
	}

	if connected {
		if err := m.ensureConfigMutable(id, drv); err != nil {
			return err
		}
		cfg, ok := drv.(TempChannelConfigurator)
		if !ok {
			return fmt.Errorf("设备不支持温度通道配置: %s", id)
		}
		if err := cfg.SetTempSource(source); err != nil {
			return err
		}
	}

	m.Lock()
	if p, exists := m.profiles[id]; exists {
		tempIdx := p.Type.TotalChannelCount() - 1
		for i := range p.Channels {
			if p.Channels[i].Index == tempIdx {
				p.Channels[i].TempSource = source
				break
			}
		}
		m.profiles[id] = p
	}
	m.Unlock()
	m.saveProfilesWithLog("device")
	return nil
}

// SetTempThermocoupleType 设置 EA2508A 温度通道热电偶类型（@17 命令，写入硬件并持久化）。
// 仅当温度源为外界热电偶（thermocouple）时允许设置；未连接时仅持久化。
func (m *DeviceManager) SetTempThermocoupleType(id string, tcType string) error {
	if !types.EA2508ATempThermocoupleTypes[tcType] {
		return fmt.Errorf("不支持的热电偶类型: %s（支持: T/K/J/E/S）", tcType)
	}

	m.RLock()
	profile, exists := m.profiles[id]
	drv, connected := m.instances[id]
	m.RUnlock()
	if !exists {
		return fmt.Errorf("device profile not found: %s", id)
	}
	if profile.Type != types.DeviceTypeEA2508A {
		return fmt.Errorf("设备不支持温度通道热电偶配置: %s（仅 EA2508A）", id)
	}

	tempIdx := profile.Type.TotalChannelCount() - 1
	tempSource := ""
	for i := range profile.Channels {
		if profile.Channels[i].Index == tempIdx {
			tempSource = profile.Channels[i].TempSource
			break
		}
	}
	if tempSource != string(types.TempSourceThermocouple) {
		return fmt.Errorf("温度源为内部传感器/PT100 时不可选择热电偶类型，请先切换为外界热电偶传感器")
	}

	if connected {
		if err := m.ensureConfigMutable(id, drv); err != nil {
			return err
		}
		cfg, ok := drv.(TempChannelConfigurator)
		if !ok {
			return fmt.Errorf("设备不支持温度通道配置: %s", id)
		}
		if err := cfg.SetTempThermocoupleType(tcType); err != nil {
			return err
		}
	}

	m.Lock()
	if p, exists := m.profiles[id]; exists {
		for i := range p.Channels {
			if p.Channels[i].Index == tempIdx {
				p.Channels[i].ThermocoupleType = tcType
				break
			}
		}
		m.profiles[id] = p
	}
	m.Unlock()
	m.saveProfilesWithLog("device")
	return nil
}

// IsAcquiring 检查指定设备是否正在采集
func (m *DeviceManager) IsAcquiring(id string) bool {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return false
	}
	return drv.IsAcquiring()
}

// IsConnected 检查设备是否连接
func (m *DeviceManager) IsConnected(id string) bool {
	m.RLock()
	drv, ok := m.instances[id]
	m.RUnlock()
	if !ok {
		return false
	}
	return drv.IsConnected()
}
