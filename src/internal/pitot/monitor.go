package pitot

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/logger"
	"yx-daq/internal/types"
)

// ==================== 实时监控（测试未运行时也推送实时数据） ====================

// StartRealtimeMonitor 启动实时数据监控
// 启动 100ms ticker 协程读所有探针实时数据 + 解析 + 发射 realtime 事件（含所有探针数据）
// 已在运行时仅更新配置；否则等待旧 goroutine 退出后再启动新的，避免新旧 goroutine 并发发射事件
func (s *PitotTraversalService) StartRealtimeMonitor(config types.PitotTraversalConfig) {
	// monitorMu 串行化 Start/Stop：避免 Stop 正在 Wait 时 Start 复用 WaitGroup
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()

	s.mu.Lock()
	if s.monitorRunning.Load() {
		// 已在运行：仅更新配置（旧 goroutine 下次迭代自动用新配置）
		s.monitorConfig = config
		s.mu.Unlock()
		return
	}
	s.monitorConfig = config
	s.mu.Unlock()

	// 等待旧 goroutine 完全退出（Stop 已调用但 Done() 尚未调用的情况）
	// 不持有 s.mu，避免与 runRealtimeMonitor 内的 RLock 死锁
	s.monitorWg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.monitorCtx, s.monitorCancel = context.WithCancel(context.Background())
	s.monitorRunning.Store(true)
	s.monitorWg.Add(1)
	go s.runRealtimeMonitor()
}

// StopRealtimeMonitor 停止实时数据监控
func (s *PitotTraversalService) StopRealtimeMonitor() {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()

	s.mu.Lock()
	if s.monitorCancel != nil {
		s.monitorCancel()
	}
	s.mu.Unlock()
	// 等待 goroutine 退出，确保下次 Start 时旧 goroutine 已彻底清理
	s.monitorWg.Wait()
}

// runRealtimeMonitor 实时监控协程
func (s *PitotTraversalService) runRealtimeMonitor() {
	defer logger.Recover("pitot-monitor")
	defer s.monitorWg.Done()
	defer s.monitorRunning.Store(false)

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.monitorCtx.Done():
			return
		case <-ticker.C:
		}

		// 如果正在执行测试，监控不推送数据（避免重复）
		if s.testRunning.Load() {
			continue
		}

		s.mu.RLock()
		config := s.monitorConfig
		s.mu.RUnlock()

		hasEnabled := false
		for _, p := range config.Probes {
			if p.Enabled {
				hasEnabled = true
				break
			}
		}
		if !hasEnabled {
			continue
		}

		s.emitRealtimeForAllProbes("monitor", "realtime", "", config)
	}
}

// StartRealtimeRecording 开始实时数据录制
// 落盘小数位按当前实时监控配置（各探针通道采集精度）解析，与界面显示一致
func (s *PitotTraversalService) StartRealtimeRecording(savePath string) error {
	s.mu.RLock()
	config := s.monitorConfig
	getter := s.channelPrecision
	s.mu.RUnlock()
	return s.realtimeRecorder.Start(savePath, ResolveProbesPrecision(config.Probes, getter))
}

// StopRealtimeRecording 停止实时数据录制
func (s *PitotTraversalService) StopRealtimeRecording() {
	s.realtimeRecorder.Stop()
}

// IsRealtimeRecording 是否正在录制实时数据
func (s *PitotTraversalService) IsRealtimeRecording() bool {
	return s.realtimeRecorder.IsRecording()
}

// dwellWithRealtime 驻留等待期间持续推送实时数据（phase=waiting）
func (s *PitotTraversalService) dwellWithRealtime(taskID string, point types.TraversalPoint, config types.PitotTraversalConfig) {
	for _, p := range config.Probes {
		if !p.Enabled {
			continue
		}
		s.testManager.UpdateProbeStatus(p.ProbeID, "waiting", point.X, point.Y)
	}
	// 一次 GetStatus() 快照替代三次独立加锁的 getter
	st := s.testManager.GetStatus()
	s.testManager.EmitProgress(taskID, st.TotalPoints, st.CompletedPoints, st.Progress, point.X, point.Y, "waiting")

	dwellDuration := time.Duration(config.DwellTimeMs) * time.Millisecond
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	deadline := time.Now().Add(dwellDuration)

	for {
		select {
		case <-s.testManager.ctx.Done():
			return
		case <-ticker.C:
		}

		// 处理暂停（暂停期间延长 deadline）
		pauseStart := time.Time{}
		for s.testManager.paused.Load() {
			if pauseStart.IsZero() {
				pauseStart = time.Now()
			}
			select {
			case <-s.testManager.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
		if !pauseStart.IsZero() {
			deadline = deadline.Add(time.Since(pauseStart))
		}

		s.emitRealtimeForAllProbes(taskID, point.ID, "waiting", config)

		if time.Now().After(deadline) {
			return
		}
	}
}

// waitForResumeWithRealtime 阻塞等待暂停解除，期间持续推送 realtime（phase=paused）
func (s *PitotTraversalService) waitForResumeWithRealtime(taskID string, point types.TraversalPoint, config types.PitotTraversalConfig) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for s.testManager.paused.Load() {
		select {
		case <-s.testManager.ctx.Done():
			return
		case <-ticker.C:
			s.emitRealtimeForAllProbes(taskID, point.ID, "paused", config)
		}
	}
}

// emitRealtimeForAllProbes 读取所有探针实时数据 + 解析 + 发射 realtime 事件（含所有探针数据）
// 数据缺失的探针静默跳过，不阻塞其他探针；
// PAtm/TAtm 读取失败时降级为 0 继续推送（实现"谁配置谁更新"），仅限频 WARN 提示。
func (s *PitotTraversalService) emitRealtimeForAllProbes(taskID, pointID, phase string, config types.PitotTraversalConfig) {
	rawDatas, _, err := s.dataProcessor.ReadAllProbesRawData(config.Probes)
	if err != nil {
		s.logRealtimeWarn(fmt.Sprintf("皮托管实时监控 PAtm/TAtm 读取失败（已降级为0继续推送）: %v", err))
		if rawDatas == nil {
			return
		}
	}

	items := make([]types.PitotProbeRealtimeItem, 0, len(config.Probes))
	for i, p := range config.Probes {
		if !p.Enabled {
			continue
		}
		rawDataPtr := rawDatas[i]
		if rawDataPtr == nil {
			continue
		}
		rawData := *rawDataPtr
		interp := s.calculator.Calculate(rawData)
		items = append(items, types.PitotProbeRealtimeItem{
			ProbeID:      p.ProbeID,
			RawData:      rawData,
			InterpResult: interp,
		})
	}

	if len(items) == 0 {
		return
	}

	s.emitAndRecordRealtime(types.PitotTraversalRealtimeEvent{
		TaskID:        taskID,
		PointID:       pointID,
		Phase:         phase,
		ProbeRealtime: items,
	})
}

// emitAndRecordRealtime 发射 realtime 事件并录制
func (s *PitotTraversalService) emitAndRecordRealtime(evt types.PitotTraversalRealtimeEvent) {
	s.testManager.EmitRealtime(evt)
	s.realtimeRecorder.Record(evt)
}

// logRealtimeWarn 实时监控专用限频 WARN 日志（同一条消息 10 秒内只打印一次）
func (s *PitotTraversalService) logRealtimeWarn(msg string) {
	now := time.Now()
	if msg == s.lastRealtimeWarnMsg && now.Sub(s.lastRealtimeWarnTime) < 10*time.Second {
		return
	}
	s.lastRealtimeWarnTime = now
	s.lastRealtimeWarnMsg = msg
	slog.Warn(msg)
}
