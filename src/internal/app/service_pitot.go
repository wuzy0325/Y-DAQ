package app

import (
	"encoding/json"
	"fmt"
	"golang.org/x/exp/slog"
	"os"
	"path/filepath"
	"time"

	"yx-daq/internal/pitot"
	"yx-daq/internal/types"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// PitotService 皮托管移位测试服务（Wails 绑定层，单实例管理 1-8 探针）
type PitotService struct {
	Core *Core
}

// StartPitotTraversal 启动皮托管移位测试（统一控制 1-8 探针）
func (s *PitotService) StartPitotTraversal(config types.PitotTraversalConfig) (string, error) {
	svc := s.Core.PitotService

	// 多设备冲突检查
	if err := pitot.CheckMotionConflict(config); err != nil {
		return "", err
	}
	if warn := pitot.CheckDeviceChannelOverlap(config); warn != "" {
		slog.Warn(warn)
	}

	// 启动所有涉及到的采集设备（去重）
	deviceIDs := pitot.CollectDeviceIDs(config)
	for _, deviceID := range deviceIDs {
		if deviceID == "" {
			continue
		}
		if !s.Core.DeviceManager.IsAcquiring(deviceID) {
			periodMs := 50
			if profile := s.Core.DeviceManager.GetProfileByID(deviceID); profile != nil && profile.PeriodMs > 0 {
				periodMs = profile.PeriodMs
			}
			if err := s.Core.DeviceManager.StartAcquisition(deviceID, periodMs); err != nil {
				return "", fmt.Errorf("启动采集设备 %s 失败: %w", deviceID, err)
			}
			maxWait := periodMs * 20
			if maxWait < 2000 {
				maxWait = 2000
			}
			pollInterval := periodMs
			if pollInterval < 50 {
				pollInterval = 50
			}
			gotFirstFrame := false
			for elapsed := 0; elapsed < maxWait; elapsed += pollInterval {
				if _, ok := s.Core.DeviceManager.GetLatestData(deviceID); ok {
					gotFirstFrame = true
					break
				}
				time.Sleep(time.Duration(pollInterval) * time.Millisecond)
			}
			// 等待超时仍未拿到首帧，提前返回错误（避免测试进入采样阶段才以 ErrDataStagnant 形式失败）
			if !gotFirstFrame {
				return "", fmt.Errorf("采集设备 %s 在 %dms 内未产生数据，请检查设备连接与采集配置", deviceID, maxWait)
			}
		}
	}

	return svc.Start(config)
}

// PausePitotTraversal 暂停皮托管移位测试
func (s *PitotService) PausePitotTraversal() {
	s.Core.PitotService.Pause()
}

// ResumePitotTraversal 恢复皮托管移位测试
func (s *PitotService) ResumePitotTraversal() {
	s.Core.PitotService.Resume()
}

// StopPitotTraversal 停止皮托管移位测试（对所有涉及到的位移机构急停）
func (s *PitotService) StopPitotTraversal() {
	svc := s.Core.PitotService
	svc.Stop()
	config := svc.GetConfig()
	controllerIDs := make(map[string]bool)
	for _, probe := range config.Probes {
		if !probe.Enabled {
			continue
		}
		if probe.MotionX.ControllerID != "" {
			controllerIDs[probe.MotionX.ControllerID] = true
		}
		if probe.MotionY.ControllerID != "" {
			controllerIDs[probe.MotionY.ControllerID] = true
		}
	}
	for mcID := range controllerIDs {
		if s.Core.MotionManager.IsConnected(mcID) {
			s.Core.EmergencyStopWithRetry(mcID)
		}
	}
}

// StartPitotRealtimeMonitor 启动皮托管实时数据监控
func (s *PitotService) StartPitotRealtimeMonitor(config types.PitotTraversalConfig) {
	s.Core.PitotService.StartRealtimeMonitor(config)
}

// StopPitotRealtimeMonitor 停止皮托管实时数据监控
func (s *PitotService) StopPitotRealtimeMonitor() {
	s.Core.PitotService.StopRealtimeMonitor()
}

// SelectAndStartPitotRealtimeRecording 弹出保存对话框选择路径后开始皮托管实时数据录制
func (s *PitotService) SelectAndStartPitotRealtimeRecording() (string, error) {
	svc := s.Core.PitotService

	dlg := s.Core.App.Dialog.SaveFile()
	dlg.SetOptions(&application.SaveFileDialogOptions{
		Title:    "选择皮托管实时数据保存位置",
		Filename: fmt.Sprintf("pitot-realtime-%s.csv", time.Now().Format("2006-01-02-15-04-05")),
	})
	dlg.AddFilter("CSV文件", "*.csv")
	dlg.AddFilter("所有文件", "*.*")
	filePath, err := dlg.PromptForSingleSelection()
	if err != nil {
		if isDialogCancelled(err) {
			return "", nil // 用户取消对话框，静默返回
		}
		return "", err
	}
	if filePath == "" {
		return "", nil // 用户取消
	}

	if err := svc.StartRealtimeRecording(filePath); err != nil {
		return "", err
	}
	return filePath, nil
}

// StopPitotRealtimeRecording 停止皮托管实时数据录制
func (s *PitotService) StopPitotRealtimeRecording() {
	s.Core.PitotService.StopRealtimeRecording()
}

// IsPitotRealtimeRecording 皮托管实时数据是否正在录制
func (s *PitotService) IsPitotRealtimeRecording() bool {
	return s.Core.PitotService.IsRealtimeRecording()
}

// GetPitotTraversalStatus 获取皮托管移位测试状态
func (s *PitotService) GetPitotTraversalStatus() types.PitotTraversalTaskStatus {
	return s.Core.PitotService.GetStatus()
}

// EstimatePitotTraversalTiming 预估皮托管移位测试耗时（预估总时长及各阶段分解）
// 按当前配置的布点距离 + 轴最大速度（移动）、驻留时间（驻留）、
// 设备出帧周期 × 采样次数（采样）计算，不产生任何硬件动作。
func (s *PitotService) EstimatePitotTraversalTiming(config types.PitotTraversalConfig) types.PitotTraversalTiming {
	return s.Core.PitotService.EstimateTiming(config)
}

// SavePitotConfig 保存皮托管移位测试配置（JSON 文件持久化）
func (s *PitotService) SavePitotConfig(config types.PitotTraversalConfig) error {
	configDir := s.Core.getConfigDir()
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	filePath := filepath.Join(configDir, "pitot_config.json")
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	// 原子写入：先写临时文件再替换，避免进程中断留下半截 JSON
	tmpPath := filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath) // 替换失败时清理临时文件，忽略清理错误
		return fmt.Errorf("替换配置文件失败: %w", err)
	}
	return nil
}

// LoadPitotConfig 加载皮托管移位测试配置
func (s *PitotService) LoadPitotConfig() (types.PitotTraversalConfig, error) {
	configDir := s.Core.getConfigDir()
	filePath := filepath.Join(configDir, "pitot_config.json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return types.PitotTraversalConfig{}, nil // 无配置返回默认
		}
		return types.PitotTraversalConfig{}, fmt.Errorf("读取配置文件失败: %w", err)
	}
	var config types.PitotTraversalConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return types.PitotTraversalConfig{}, fmt.Errorf("解析配置文件失败: %w", err)
	}
	return config, nil
}
