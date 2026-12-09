package five_hole

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/exp/slog"
	"sync"
	"sync/atomic"
	"time"

	"yx-daq/internal/logger"
	"yx-daq/internal/types"
)

// ==================== 服务 ====================

// FiveHoleTraversalService 五孔移位测试服务
// 照三孔 ThreeHoleTraversalService，但支持多探针：
// - interpolators map[probeID]*FiveHoleInterpolator（每探针独立校准）
// - calibInfos map[probeID][]FiveHoleCalibFileInfo
// - 实时监控协程（100ms ticker）读所有探针实时数据 + 插值 + 发射 realtime 事件
type FiveHoleTraversalService struct {
	mu sync.RWMutex

	interpolators map[string]*FiveHoleInterpolator
	calibInfos    map[string][]types.FiveHoleCalibFileInfo

	motionCoordinator       *MotionCoordinator
	probeAxisMover          FiveHoleProbeAxisMover
	probeAxisWaiter         FiveHoleProbeAxisWaiter
	// probeAxisPositionGetter 用于测试开始前保存初始位置、测试结束后回到初始位置
	// 未设置（如单元测试）时跳过返回初始位置逻辑
	probeAxisPositionGetter FiveHoleProbeAxisPositionGetter
	// probeAxisKindGetter 用于扇面模式启动前校验 MotionX=线性轴、MotionY=旋转轴
	// 未设置（如单元测试）时跳过扇面轴类型校验
	probeAxisKindGetter FiveHoleAxisKindGetter
	// axisSpeedGetter 用于耗时预估（移动耗时 = 距离 / 轴最大速度）
	// 未设置（如单元测试）时移动耗时按 0 计
	axisSpeedGetter FiveHoleAxisSpeedGetter
	// devicePeriodGetter 用于耗时预估（采样耗时 = 采样次数 × 最慢设备出帧周期）
	// 未设置（如单元测试）时按默认 50ms 周期计
	devicePeriodGetter FiveHoleDevicePeriodGetter
	// controllerNameGetter 用于数据点保存时把 ControllerID 转为机构名
	// 未设置（如单元测试）时回退到 ID
	controllerNameGetter FiveHoleControllerNameGetter
	// returnToInitialDone 返回初始位置完成回调（测试用），生产代码应保持 nil
	returnToInitialDone FiveHoleReturnToInitialDoneCallback
	// channelPrecision 设备通道采集精度查询（落盘小数位与界面显示对齐）；未注入时用默认精度
	channelPrecision types.ChannelPrecisionGetter
	dataProcessor    *DataProcessor
	eventHandler     *EventHandler
	testManager      *TestManager
	realtimeRecorder *RealtimeRecorder

	// 实时监控相关
	monitorRunning atomic.Bool
	monitorCtx     context.Context
	monitorCancel  context.CancelFunc
	monitorConfig  types.FiveHoleTraversalConfig
	monitorWg      sync.WaitGroup // 等待监控 goroutine 退出，避免 Stop+Start 快速切换时 race
	// 标记是否正在执行测试，避免监控和测试数据冲突
	testRunning atomic.Bool
	// 实时监控 WARN 日志限频（避免 100ms 刷屏）
	lastRealtimeWarnTime time.Time
	lastRealtimeWarnMsg  string

	eventPublisher FiveHoleEventPublisher
}

// NewFiveHoleTraversalService 创建五孔移位测试服务
// 初始化 testManager、dataProcessor、realtimeRecorder、空 interpolators map
func NewFiveHoleTraversalService(publisher FiveHoleEventPublisher) *FiveHoleTraversalService {
	testManager := NewTestManager(publisher)
	dataProcessor := NewDataProcessor()
	realtimeRecorder := NewRealtimeRecorder()

	// 占位运动协调器（mover/waiter 为 nil，SetProbeAxisMover/SetProbeAxisWaiter 时重建）
	motionCoordinator := NewMotionCoordinator(nil, nil)

	service := &FiveHoleTraversalService{
		interpolators:     make(map[string]*FiveHoleInterpolator),
		calibInfos:        make(map[string][]types.FiveHoleCalibFileInfo),
		testManager:       testManager,
		dataProcessor:     dataProcessor,
		realtimeRecorder:  realtimeRecorder,
		motionCoordinator: motionCoordinator,
		eventPublisher:    publisher,
	}

	// 初始化事件处理器
	service.eventHandler = NewEventHandler(testManager, dataProcessor, publisher)

	// 实时监控 ctx 初始为已取消
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	service.monitorCtx = ctx
	service.monitorCancel = cancel

	return service
}

// SetMultiDeviceBatchGetter 设置多设备批量通道数据获取函数（委托 dataProcessor）
func (s *FiveHoleTraversalService) SetMultiDeviceBatchGetter(getter FiveHoleMultiDeviceBatchGetter) {
	s.dataProcessor.SetBatchGetter(getter)
}

// SetDataArrivalSignal 设置"设备新帧到达"通知通道（委托 dataProcessor）
// 采样等待新帧由该信号驱动：设备每入库一帧数据即触发一次采样，
// 采样率等于采集设备出帧速率（不再受固定轮询间隔限制）
func (s *FiveHoleTraversalService) SetDataArrivalSignal(ch <-chan struct{}) {
	s.dataProcessor.SetDataArrivalSignal(ch)
}

// SetChannelPrecisionGetter 设置设备通道采集精度查询（可选依赖 Setter 注入）
// 用于 CSV 保存/实时录制的小数位与界面显示保持一致；未注入时用默认精度
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetChannelPrecisionGetter(get types.ChannelPrecisionGetter) {
	s.mu.Lock()
	s.channelPrecision = get
	s.mu.Unlock()
	s.eventHandler.SetChannelPrecisionGetter(get)
}

// SetProbeAxisMover 设置探针单轴运动控制函数（创建 MotionCoordinator 并保存）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
// 运行期热替换未对 motionCoordinator 字段做同步保护，运行中调用会与 runTestLoop 产生 data race。
func (s *FiveHoleTraversalService) SetProbeAxisMover(mover FiveHoleProbeAxisMover) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisMover = mover
	s.motionCoordinator = NewMotionCoordinator(mover, s.probeAxisWaiter)
}

// SetProbeAxisWaiter 设置探针单轴运动等待函数（更新 MotionCoordinator）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
// 运行期热替换未对 motionCoordinator 字段做同步保护，运行中调用会与 runTestLoop 产生 data race。
func (s *FiveHoleTraversalService) SetProbeAxisWaiter(waiter FiveHoleProbeAxisWaiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisWaiter = waiter
	s.motionCoordinator = NewMotionCoordinator(s.probeAxisMover, waiter)
}

// SetProbeAxisPositionGetter 设置探针单轴当前位置获取函数
// 用于测试开始前保存初始位置、测试结束后回到初始位置
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetProbeAxisPositionGetter(getter FiveHoleProbeAxisPositionGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisPositionGetter = getter
}

// SetAxisKindGetter 设置单轴类型获取函数
// 用于扇面模式启动前校验 MotionX=线性轴、MotionY=旋转轴
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetAxisKindGetter(getter FiveHoleAxisKindGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisKindGetter = getter
}

// SetAxisSpeedGetter 设置单轴最大速度获取函数
// 用于耗时预估：移动耗时 = 点位间距离 / 轴最大速度
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetAxisSpeedGetter(getter FiveHoleAxisSpeedGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.axisSpeedGetter = getter
}

// SetDevicePeriodGetter 设置采集设备出帧周期获取函数（单位 ms）
// 用于耗时预估：采样耗时 = 采样次数 × 最慢设备出帧周期
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetDevicePeriodGetter(getter FiveHoleDevicePeriodGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devicePeriodGetter = getter
}

// SetControllerNameGetter 设置位移机构名获取函数
// 用于数据点保存时把 ControllerID 转为用户可读的机构名
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetControllerNameGetter(getter FiveHoleControllerNameGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.controllerNameGetter = getter
}

// resolveControllerName 把 ControllerID 转为机构名，getter 未设置或未找到时回退到 ID
func (s *FiveHoleTraversalService) resolveControllerName(controllerID string) string {
	s.mu.RLock()
	getter := s.controllerNameGetter
	s.mu.RUnlock()
	if getter == nil {
		return controllerID
	}
	if name := getter(controllerID); name != "" {
		return name
	}
	return controllerID
}

// SetReturnToInitialDoneCallback 设置返回初始位置完成回调（测试用）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *FiveHoleTraversalService) SetReturnToInitialDoneCallback(cb FiveHoleReturnToInitialDoneCallback) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returnToInitialDone = cb
}

// SetEventPublisher 设置事件发布器（可选，便于测试替换）
func (s *FiveHoleTraversalService) SetEventPublisher(publisher FiveHoleEventPublisher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eventPublisher = publisher
	s.testManager.eventPublisher = publisher
	s.eventHandler.eventPublisher = publisher
}

// LoadCalibFiles 为指定探针创建/获取 interpolator 并加载校准文件
func (s *FiveHoleTraversalService) LoadCalibFiles(probeID string, filePaths []string) error {
	if probeID == "" {
		return fmt.Errorf("probeID 不能为空")
	}

	s.mu.Lock()
	interpolator, ok := s.interpolators[probeID]
	if !ok {
		interpolator = NewFiveHoleInterpolator()
		s.interpolators[probeID] = interpolator
	}
	s.mu.Unlock()

	if err := interpolator.LoadCalibFiles(filePaths); err != nil {
		return fmt.Errorf("探针%s 加载校准文件失败: %w", probeID, err)
	}

	s.mu.Lock()
	s.calibInfos[probeID] = interpolator.GetCalibInfo()
	s.mu.Unlock()

	return nil
}

// IsCalibLoaded 指定探针的校准文件是否已加载
func (s *FiveHoleTraversalService) IsCalibLoaded(probeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	interpolator, ok := s.interpolators[probeID]
	if !ok {
		return false
	}
	return interpolator.IsLoaded()
}

// GetCalibInfo 获取指定探针的校准文件信息
func (s *FiveHoleTraversalService) GetCalibInfo(probeID string) []types.FiveHoleCalibFileInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.calibInfos[probeID]
}

// ==================== 实时监控（测试未运行时也推送实时数据） ====================

// StartRealtimeMonitor 启动实时数据监控
// 启动 100ms ticker 协程读所有探针实时数据 + 插值 + 发射 realtime 事件（含所有探针数据）
// 已在运行时仅更新配置；否则等待旧 goroutine 退出后再启动新的，避免新旧 goroutine 并发发射事件
func (s *FiveHoleTraversalService) StartRealtimeMonitor(config types.FiveHoleTraversalConfig) {
	s.mu.Lock()
	if s.monitorRunning.Load() {
		// 已在运行：仅更新配置（旧 goroutine 下次迭代自动用新配置）
		s.monitorConfig = config
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	// 等待旧 goroutine 完全退出（Stop 已调用但 Done() 尚未调用的情况）
	// 不持锁以避免与 runRealtimeMonitor 内的 RLock 死锁
	s.monitorWg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	// 双重检查：Wait 期间可能有并发 Start 启动了新 goroutine
	if s.monitorRunning.Load() {
		s.monitorConfig = config
		return
	}

	s.monitorConfig = config
	s.monitorCtx, s.monitorCancel = context.WithCancel(context.Background())
	s.monitorRunning.Store(true)
	s.monitorWg.Add(1)
	go s.runRealtimeMonitor()
}

// StopRealtimeMonitor 停止实时数据监控
func (s *FiveHoleTraversalService) StopRealtimeMonitor() {
	s.mu.Lock()
	if s.monitorCancel != nil {
		s.monitorCancel()
	}
	s.mu.Unlock()
	// 等待 goroutine 退出，确保下次 Start 时旧 goroutine 已彻底清理
	s.monitorWg.Wait()
}

// runRealtimeMonitor 实时监控协程
func (s *FiveHoleTraversalService) runRealtimeMonitor() {
	defer logger.Recover("five-hole-monitor")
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

		// 没有启用探针则跳过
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
func (s *FiveHoleTraversalService) StartRealtimeRecording(savePath string) error {
	s.mu.RLock()
	config := s.monitorConfig
	getter := s.channelPrecision
	s.mu.RUnlock()
	return s.realtimeRecorder.Start(savePath, ResolveProbesPrecision(config.Probes, getter))
}

// StopRealtimeRecording 停止实时数据录制
func (s *FiveHoleTraversalService) StopRealtimeRecording() {
	s.realtimeRecorder.Stop()
}

// IsRealtimeRecording 是否正在录制实时数据
func (s *FiveHoleTraversalService) IsRealtimeRecording() bool {
	return s.realtimeRecorder.IsRecording()
}

// ==================== 测试生命周期 ====================

// Start 启动测试
// 校验 config.Validate()、每探针 IsCalibLoaded、初始化 csvWriters、testManager.Start、go runTestLoop
// 测试开始前若已设置 probeAxisPositionGetter，会保存每根启用探针 α/β 轴的当前位置作为初始位置，
// 测试循环退出时（自然完成 / 取消 / 致命错误）会尝试把探针移动回初始位置。
func (s *FiveHoleTraversalService) Start(config types.FiveHoleTraversalConfig) (string, error) {
	// 验证配置
	if err := config.Validate(); err != nil {
		return "", fmt.Errorf("配置验证失败: %w", err)
	}

	// 共用轴位：归一化到各探针（副本），后续流程（轴类型校验/初始位置/CSV/测试循环）统一使用
	config = config.ApplySharedMotion()

	// 扇面模式：校验每根启用探针 MotionX=线性轴、MotionY=旋转轴
	// probeAxisKindGetter 未设置（如单元测试）时跳过校验
	if config.Layout.Pattern == types.TraversalPatternFan {
		if err := s.validateFanAxisKinds(config); err != nil {
			return "", fmt.Errorf("扇面轴类型校验失败: %w", err)
		}
	}

	// 检查每探针校准文件是否已加载
	for _, p := range config.Probes {
		if !p.Enabled {
			continue
		}
		if !s.IsCalibLoaded(p.ProbeID) {
			return "", fmt.Errorf("探针%s 校准文件未载入", p.ProbeID)
		}
	}

	// 保存每根启用探针 α/β 轴的初始位置，用于测试结束后回到初始位置
	// 获取失败时仅记录警告，不阻塞测试启动（用户可能未连接运动控制器）
	initialPositions := s.captureInitialPositions(config)

	// 预估耗时（移动 = 距离/轴速，驻留 = 配置值，采样 = 采样次数×最慢设备出帧周期）
	// 须在 testManager.Start 之前写入：Start 重置实测累计但保留预估静态部分
	s.testManager.SetTimingEstimate(s.estimateTimingForTest(config, initialPositions))

	// 标记测试开始
	s.testRunning.Store(true)

	// 初始化 CSV 写入器
	if err := s.eventHandler.OnTestStart(config); err != nil {
		s.testRunning.Store(false)
		return "", err
	}

	// 启动测试
	taskID, err := s.testManager.Start(config)
	if err != nil {
		// 回滚 CSV 文件：OnTestStart 已为每个启用探针创建 csvWriter，
		// testManager.Start 失败时测试循环不会启动，需要手动关闭避免空 CSV 残留
		s.eventHandler.CloseCSVWriters()
		s.eventHandler.OnFatalError(fmt.Sprintf("启动测试失败: %v", err))
		s.testRunning.Store(false)
		return "", err
	}

	// 启动测试协程
	doneCloseOnce := &sync.Once{}
	go func() {
		defer logger.Recover("five-hole-test-loop")
		defer doneCloseOnce.Do(func() {
			s.testManager.CloseDoneCh()
		})
		s.runTestLoop(taskID, config, initialPositions)
	}()

	return taskID, nil
}

// Pause 暂停测试
func (s *FiveHoleTraversalService) Pause() {
	s.testManager.Pause()
}

// Resume 恢复测试
func (s *FiveHoleTraversalService) Resume() {
	s.testManager.Resume()
}

// Stop 停止测试
// 注意：不调用 StopRealtimeMonitor()——与 runTestLoop defer 自然完成路径行为一致，
// 让 testRunning=false 后实时监控 goroutine 自动恢复推送 five-hole:realtime 事件，
// 避免用户点击"停止"后五孔界面实时数值不再刷新。
// 资源清理由 Core.Shutdown() 兜底调用 StopRealtimeMonitor() 完成。
//
// 有意覆盖 coding-standards.md §1.10「资源清理」：用户主动 Stop 后实时监控 goroutine
// 仍存活属设计意图（保持画面实时数据流），不属于"资源泄漏"。reviewer 请勿仅据 §1.10
// 自动恢复 StopRealtimeMonitor() 调用——需先确认该 UX 决策已被废弃。
func (s *FiveHoleTraversalService) Stop() {
	s.testManager.Stop()

	time.Sleep(100 * time.Millisecond)

	s.testRunning.Store(false)
}

// GetStatus 获取测试状态
func (s *FiveHoleTraversalService) GetStatus() types.FiveHoleTraversalTaskStatus {
	return s.testManager.GetStatus()
}

// GetConfig 获取当前测试配置
func (s *FiveHoleTraversalService) GetConfig() types.FiveHoleTraversalConfig {
	return s.testManager.GetConfig()
}

// ==================== 耗时预估 ====================

// EstimateTiming 预估给定配置的理论总耗时（供界面在未启动时显示"预估总时长"）
// 首点移动距离因当前位置未知按 0 计（实际启动时 Start 会用保存的初始位置重算）
// 配置非法（如布点生成失败）时返回零值，不返回错误——预估属辅助信息，不应阻塞界面
func (s *FiveHoleTraversalService) EstimateTiming(config types.FiveHoleTraversalConfig) types.FiveHoleTraversalTiming {
	config = config.ApplySharedMotion()
	points, err := generatePoints(config)
	if err != nil {
		return types.FiveHoleTraversalTiming{}
	}
	return s.buildTimingEstimator().estimate(config, points, nil)
}

// estimateTimingForTest 测试启动时的预估：用保存的初始位置计算首点移动距离
func (s *FiveHoleTraversalService) estimateTimingForTest(config types.FiveHoleTraversalConfig, initialPositions map[string]types.TraversalPoint) types.FiveHoleTraversalTiming {
	points, err := generatePoints(config)
	if err != nil {
		return types.FiveHoleTraversalTiming{}
	}
	return s.buildTimingEstimator().estimate(config, points, initialPositions)
}

// buildTimingEstimator 组装预估器（拷贝 getter，避免估算期间长期持锁）
func (s *FiveHoleTraversalService) buildTimingEstimator() *timingEstimator {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &timingEstimator{
		axisSpeed:    s.axisSpeedGetter,
		devicePeriod: s.devicePeriodGetter,
	}
}

// ==================== 测试主循环 ====================

// runTestLoop 测试主循环
// 对每个布点：
//  1. MotionCoordinator.MoveAllProbesToPoint 移动所有探针
//  2. 发射 progress（phase=moving）
//  3. 驻留 config.DwellTimeMs，期间每 100ms 发射 realtime（phase=waiting）
//  4. 采样 config.SamplesPerPoint 次，无采样间隔：由设备推帧驱动，
//     采集设备每发来一帧新数据即采样一次（首次立即取当前帧）
//  5. 每探针 OutlierFilteredAvg 各压力通道 → FiveHoleRawData → Calculate → DataPoint
//  6. 每探针 csvWriter.AppendPoint + eventHandler.OnDataPointAcquired
//  7. 更新统一进度 +1，发射 progress（phase=completed）
//  8. 检查 Pause/Cancel
//  完成后 eventHandler.OnTestComplete
//  测试循环退出时（自然完成 / 取消 / 致命错误）尝试把所有探针移动回 initialPositions 保存的初始位置。
func (s *FiveHoleTraversalService) runTestLoop(taskID string, config types.FiveHoleTraversalConfig, initialPositions map[string]types.TraversalPoint) {
	points, err := generatePoints(config)
	if err != nil {
		s.eventHandler.OnFatalError(fmt.Sprintf("生成布点失败: %v", err))
		return
	}
	totalPoints := len(points)

	s.testManager.EmitProgress(taskID, totalPoints, 0, 0, 0, 0, "starting")

	// 保存当前代际号，用于检测是否被新测试取代
	myGen := s.testManager.testGen.Load()

	// 测试循环退出时（自然完成 / 取消 / 致命错误）必须重置 testRunning，
	// 否则 runRealtimeMonitor 会因 testRunning=true 永远 continue，导致测试完成后画面数据不再更新
	defer func() {
		s.testRunning.Store(false)
		// 自然完成：当前代际未变且状态仍为 running 时标记 completed，
		// 前端据此自动停止（暂停/停止按钮置灰，可导出数据）
		// （用户取消已被 Stop 置 idle、致命错误已被 EmitFatalError 置 error、被新测试取代时 testGen 已变）
		if s.testManager.testGen.Load() == myGen && s.testManager.GetStatus().Status == types.TraversalStatusRunning {
			s.testManager.SetStatus(types.TraversalStatusCompleted)
		}
		// 冻结实际总耗时：完成事件之后不再累计（返回初始位置等收尾动作不计入测试耗时）
		s.testManager.StopTiming()
		// 先发射完成事件，让 UI 立即收到测试结束信号；
		// 再尝试把所有探针移动回测试开始前的初始位置（可能耗时数秒），
		// 失败时仅记录警告，不影响已发射的完成事件。
		s.eventHandler.OnTestComplete(taskID, s.testManager.GetStatus().Status)
		s.returnToInitialPositions(config, initialPositions)
	}()

	// 预计算启用探针索引
	enabledIndices := make([]int, 0, len(config.Probes))
	for i, p := range config.Probes {
		if p.Enabled {
			enabledIndices = append(enabledIndices, i)
		}
	}

	completed := 0
	for _, point := range points {
		if s.testManager.ctx.Err() != nil {
			return
		}

		// 检测是否已被新 Start() 取代
		if s.testManager.testGen.Load() != myGen {
			return
		}

		// 处理暂停状态
		for s.testManager.paused.Load() {
			select {
			case <-s.testManager.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}

		// 更新当前点位信息
		s.testManager.mu.Lock()
		s.testManager.status.CurrentPoint = &point
		s.testManager.mu.Unlock()

		// 更新探针 phase=moving
		for _, idx := range enabledIndices {
			s.testManager.UpdateProbeStatus(config.Probes[idx].ProbeID, "moving", point.X, point.Y)
		}

		// 1. 发射 progress（phase=moving）
		// 必须在运动前发射：MoveAllProbesToPoint 会阻塞直到运动完成，
		// 若在其后发射，运动期间 UI 会一直停留在上一阶段的 phase，不会显示"移动中"。
		s.testManager.EmitProgress(taskID, totalPoints, completed, s.testManager.GetStatus().Progress, point.X, point.Y, "moving")

		// 2. 移动所有启用探针到指定点位
		// 实测移动耗时（失败也计入：已发生的运动同样消耗时间）
		endMovePhase := s.testManager.BeginPhase(PhaseMove)
		moveErr := s.motionCoordinator.MoveAllProbesToPoint(point, config.Probes, config.Layout, config.MotionTimeoutMs)
		endMovePhase()
		if moveErr != nil {
			if !s.testManager.running.Load() {
				return
			}
			s.eventHandler.OnTestError(point.ID, moveErr)
			continue
		}

		// 检查取消
		if s.testManager.ctx.Err() != nil {
			return
		}

		// 3. 驻留 config.DwellTimeMs，期间每 100ms 发射 realtime（phase=waiting）
		endDwellPhase := s.testManager.BeginPhase(PhaseDwell)
		s.dwellWithRealtime(taskID, point, config)
		endDwellPhase()

		// 检查取消
		if s.testManager.ctx.Err() != nil {
			return
		}

		// 4. 采样 config.SamplesPerPoint 次（phase=acquiring）
		// 与三孔 data_processor.go 对齐：采样阶段发射 progress phase=acquiring，
		// 否则 UI 徽标/布点图会一直停留在"稳定中"，不会切换到"采集中"。
		s.testManager.EmitProgress(taskID, totalPoints, completed, s.testManager.GetStatus().Progress, point.X, point.Y, "acquiring")
		endSamplePhase := s.testManager.BeginPhase(PhaseSample)
		probeSamples, cancelled := s.samplePoint(taskID, point, config, enabledIndices)
		endSamplePhase()
		if cancelled {
			return
		}

		// 5. 每探针：OutlierFilteredAvg 各压力通道 → FiveHoleRawData → Calculate → DataPoint
		if s.aggregateProbeData(point, config, enabledIndices, probeSamples) {
			return
		}
		// 该点位三段实测完成：累计已测点位数（界面据此折算"每点实际耗时"）
		s.testManager.AddTimingPoint()

		// 7. 更新统一进度 +1
		// 不在此处发"完成"阶段事件：中间点位的完成状态由下一点位的 phase=moving
		// 事件自然带出（携带递增后的 completed），否则会闪现一次无意义的"完成"。
		completed++
		s.testManager.UpdateProgress(completed, totalPoints, &point)

		// 更新探针 phase=completed（探针级状态，不驱动 UI 阶段标签）
		for _, idx := range enabledIndices {
			s.testManager.UpdateProbeStatus(config.Probes[idx].ProbeID, "completed", point.X, point.Y)
		}

		// 8. 检查 Pause/Cancel
		if s.testManager.ctx.Err() != nil {
			return
		}
	}

	// 全部点位处理完毕：整轮仅此一次 phase=completed，让前端进度条/布点图推进到最后一点。
	// 使用真实 completed 计数（运动失败的点位会 continue 且不计入），
	// 避免把被跳过的点位误报为 100% 完成。
	if len(points) > 0 {
		last := points[len(points)-1]
		progress := 0.0
		if totalPoints > 0 {
			progress = float64(completed) / float64(totalPoints) * 100
		}
		s.testManager.EmitProgress(taskID, totalPoints, completed, progress, last.X, last.Y, "completed")
	}
}

// samplePoint 执行单个点位的采样流程，返回各探针的原始数据样本。
// cancelled=true 表示测试被取消或暂停期间被取消，调用方应立即返回。
func (s *FiveHoleTraversalService) samplePoint(taskID string, point types.TraversalPoint, config types.FiveHoleTraversalConfig, enabledIndices []int) (probeSamples map[string][]types.FiveHoleRawData, cancelled bool) {
	probeSamples = make(map[string][]types.FiveHoleRawData)
	var lastFrameSeq map[string]int64 // 首次采样不等待新帧

	for i := 0; i < config.SamplesPerPoint; i++ {
		if err := s.testManager.CheckCancelled(); err != nil {
			return probeSamples, true
		}
		// 暂停期间持续推送 realtime 让用户观察设备实时状态以判断故障原因
		s.waitForResumeWithRealtime(taskID, point, config)
		if err := s.testManager.CheckCancelled(); err != nil {
			return probeSamples, true
		}

		// 首次采样立即取当前帧；后续采样等待所有设备产生新帧（帧序号前进，2 秒超时）
		if i > 0 && lastFrameSeq != nil {
			deviceIDs := CollectDeviceIDs(config)
			newSeq, err := s.dataProcessor.WaitForFreshData(deviceIDs, lastFrameSeq, 2*time.Second)
			if err != nil {
				if errors.Is(err, ErrDataStagnant) {
					// 设备数据停滞：自动暂停，等待用户恢复后重新采样当前点位
					s.testManager.Pause()
					s.eventHandler.OnTestError(point.ID, fmt.Errorf("点位(%.2f,%.2f) 采集设备数据停滞，已自动暂停，请检查设备后点击恢复: %w", point.X, point.Y, err))
					// 暂停期间持续推送 realtime 让用户观察设备状态以判断故障原因
					s.waitForResumeWithRealtime(taskID, point, config)
					if err := s.testManager.CheckCancelled(); err != nil {
						return probeSamples, true
					}
					// 恢复后重新从第一次采样开始当前点位
					probeSamples = make(map[string][]types.FiveHoleRawData)
					lastFrameSeq = nil
					i = -1 // for 循环 i++ 后变为 0
					continue
				}
				s.eventHandler.OnTestError(point.ID, err)
				break
			}
			lastFrameSeq = newSeq
		}

		// 读取所有探针原始数据（PAtm/TAtm 按各探针数据源配置解析）
		rawDatas, currentSeq, err := s.dataProcessor.ReadAllProbesRawData(config.Probes)
		if err != nil {
			// PAtm/TAtm 等读取失败：丢弃本点位已收集的部分样本，避免混入不同 PAtm 上下文导致 3σ 失真
			// 下轮 WaitForFreshData 会因 PAtm 设备无新帧触发 ErrDataStagnant → 自动暂停 + OnTestError
			probeSamples = make(map[string][]types.FiveHoleRawData)
			s.eventHandler.OnTestError(point.ID, err)
			break
		}
		lastFrameSeq = currentSeq

		// 每探针收集样本 + 构建 realtime items
		realtimeItems := make([]types.FiveHoleProbeRealtimeItem, 0, len(enabledIndices))
		for _, idx := range enabledIndices {
			probe := config.Probes[idx]
			rawDataPtr := rawDatas[idx]
			if rawDataPtr == nil {
				continue // 该探针本轮无数据，静默跳过
			}
			rawData := *rawDataPtr
			probeSamples[probe.ProbeID] = append(probeSamples[probe.ProbeID], rawData)

			// 插值（占位，结果 invalid）
			interp := s.calculateForProbe(probe.ProbeID, rawData)
			realtimeItems = append(realtimeItems, types.FiveHoleProbeRealtimeItem{
				ProbeID:      probe.ProbeID,
				RawData:      rawData,
				InterpResult: interp,
			})
			// 更新探针实时数据
			s.testManager.UpdateProbeData(probe.ProbeID, &rawData, &interp)
		}

		// 每次采样发射 realtime（phase=acquiring）
		s.emitAndRecordRealtime(types.FiveHoleTraversalRealtimeEvent{
			TaskID:        taskID,
			PointID:       point.ID,
			Phase:         "acquiring",
			ProbeRealtime: realtimeItems,
		})
		// 不额外 sleep：采样节奏完全由设备推帧决定——
		// 下一轮循环的 WaitForFreshData 会阻塞到设备发来新帧，来一帧采一帧。
	}
	return probeSamples, false
}

// aggregateProbeData 对各探针的采样数据执行落盘。
// 默认（平均模式）：3σ 滤波平均后每点位保存一个数据点；
// 原始数据模式（config.DataMode=raw）：先逐个采样帧保存原始数据及其插值结果（不平均），
// 随后再追加一行 3σ 滤波平均值（SampleCount=采样数），便于与原始帧对比。
// fatalError=true 表示发生致命错误，调用方应立即返回停止测试。
func (s *FiveHoleTraversalService) aggregateProbeData(point types.TraversalPoint, config types.FiveHoleTraversalConfig, enabledIndices []int, probeSamples map[string][]types.FiveHoleRawData) (fatalError bool) {
	for _, idx := range enabledIndices {
		probe := config.Probes[idx]
		samples := probeSamples[probe.ProbeID]
		if len(samples) == 0 {
			s.eventHandler.OnTestError(point.ID, fmt.Errorf("探针%s 无有效样本", probe.ProbeID))
			continue
		}

		// 原始数据模式：先逐个采样帧保存原始数据（不平均），
		// 再走下方平均逻辑追加一行平均值，供用户对比。
		if config.DataMode == types.FiveHoleDataModeRaw {
			if s.saveRawSamples(point, probe, samples) {
				return true
			}
		}

		// 平均数据点（原始数据模式下为追加的"平均"行；平均模式下为唯一一行）
		if s.appendDataPoint(point, probe.ProbeID, s.buildAvgDataPoint(point, probe, samples)) {
			return true
		}
	}
	return false
}

// buildAvgDataPoint 对采样样本做 3σ 滤波平均后构建数据点（SampleCount=采样数）
func (s *FiveHoleTraversalService) buildAvgDataPoint(point types.TraversalPoint, probe types.FiveHoleProbeConfig, samples []types.FiveHoleRawData) types.FiveHoleTraversalDataPoint {
	avgData := types.FiveHoleRawData{
		P1:   OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.P1 })),
		P2:   OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.P2 })),
		P3:   OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.P3 })),
		P4:   OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.P4 })),
		P5:   OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.P5 })),
		PAtm: OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.PAtm })),
		TAtm: OutlierFilteredAvg(mapField5H(samples, func(r types.FiveHoleRawData) float64 { return r.TAtm })),
	}

	// 对平均数据执行插值（占位，结果 invalid）
	interp := s.calculateForProbe(probe.ProbeID, avgData)
	return s.buildDataPoint(point, probe, avgData, interp, len(samples))
}

// saveRawSamples 原始数据模式：逐个采样帧落盘原始数据 + 各自插值结果（不平均）
// fatalError=true 表示发生致命错误，调用方应立即返回停止测试。
func (s *FiveHoleTraversalService) saveRawSamples(point types.TraversalPoint, probe types.FiveHoleProbeConfig, samples []types.FiveHoleRawData) (fatalError bool) {
	for _, sample := range samples {
		interp := s.calculateForProbe(probe.ProbeID, sample)
		dataPoint := s.buildDataPoint(point, probe, sample, interp, 1)
		if s.appendDataPoint(point, probe.ProbeID, dataPoint) {
			return true
		}
	}
	return false
}

// buildDataPoint 组装单个移位测试数据点（点位/方向机构信息 + 原始数据 + 插值结果）
func (s *FiveHoleTraversalService) buildDataPoint(point types.TraversalPoint, probe types.FiveHoleProbeConfig, rawData types.FiveHoleRawData, interp types.FiveHoleInterpolationResult, sampleCount int) types.FiveHoleTraversalDataPoint {
	return types.FiveHoleTraversalDataPoint{
		PointID:         point.ID,
		ProbeID:         probe.ProbeID,
		X:               point.X,
		Y:               point.Y,
		XControllerName: s.resolveControllerName(probe.MotionX.ControllerID),
		XAxis:           probe.MotionX.Axis,
		YControllerName: s.resolveControllerName(probe.MotionY.ControllerID),
		YAxis:           probe.MotionY.Axis,
		RawData:         rawData,
		InterpResult:    interp,
		SampleCount:     sampleCount,
		Timestamp:       time.Now().UnixMilli(),
	}
}

// appendDataPoint 写入单个数据点（CSV + 事件累积），致命错误时返回 true 并停止测试
func (s *FiveHoleTraversalService) appendDataPoint(point types.TraversalPoint, probeID string, dataPoint types.FiveHoleTraversalDataPoint) (fatalError bool) {
	if err := s.eventHandler.OnDataPointAcquired(probeID, dataPoint); err != nil {
		slog.Error("处理数据点失败", "probe", probeID, "point", point.ID, "err", err)
		if s.testManager.running.Load() {
			s.testManager.EmitFatalError(fmt.Sprintf("处理数据点失败: %v", err))
		}
		return true
	}
	return false
}

// dwellWithRealtime 驻留等待期间持续推送实时数据（phase=waiting）
func (s *FiveHoleTraversalService) dwellWithRealtime(taskID string, point types.TraversalPoint, config types.FiveHoleTraversalConfig) {
	// 更新探针 phase=waiting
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
			pauseStart = time.Time{}
		}

		// 推送实时数据
		s.emitRealtimeForAllProbes(taskID, point.ID, "waiting", config)

		if time.Now().After(deadline) {
			return
		}
	}
}

// waitForResumeWithRealtime 阻塞等待暂停解除，期间持续推送 realtime（phase=paused）
// 用于采样阶段的暂停（用户主动暂停或数据停滞自动暂停），让 UI 能实时观察设备状态以判断故障原因
func (s *FiveHoleTraversalService) waitForResumeWithRealtime(taskID string, point types.TraversalPoint, config types.FiveHoleTraversalConfig) {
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

// emitRealtimeForAllProbes 读取所有探针实时数据 + 插值 + 发射 realtime 事件（含所有探针数据）
// 实时监控场景不使用 timestamp 去重，每次都取当前最新帧
// 数据缺失的探针静默跳过，不阻塞其他探针
// PAtm/TAtm 读取失败时降级为 0 继续推送（实现"谁配置谁更新"），仅限频 WARN 提示
func (s *FiveHoleTraversalService) emitRealtimeForAllProbes(taskID, pointID, phase string, config types.FiveHoleTraversalConfig) {
	rawDatas, _, err := s.dataProcessor.ReadAllProbesRawData(config.Probes)
	if err != nil {
		// PAtm/TAtm 读取失败：results 中各探针 P1-P5 仍完整，降级为 0 继续推送（"谁配置谁更新"）
		// 仅限频 WARN 提示用户大气压基准不可信，但不阻塞已配置探针的实时观察
		s.logRealtimeWarn(fmt.Sprintf("五孔实时监控 PAtm/TAtm 读取失败（已降级为0继续推送）: %v", err))
		// 致命错误（如 batchGetter 未设置）会返回 nil rawDatas，无数据可推送
		if rawDatas == nil {
			return
		}
		// PAtm/TAtm 失败但 rawDatas 有数据，继续走下面的 results 处理
	}

	items := make([]types.FiveHoleProbeRealtimeItem, 0, len(config.Probes))
	for i, p := range config.Probes {
		if !p.Enabled {
			continue
		}
		rawDataPtr := rawDatas[i]
		if rawDataPtr == nil {
			continue // 该探针本轮无数据，静默跳过
		}
		rawData := *rawDataPtr
		interp := s.calculateForProbe(p.ProbeID, rawData)
		items = append(items, types.FiveHoleProbeRealtimeItem{
			ProbeID:      p.ProbeID,
			RawData:      rawData,
			InterpResult: interp,
		})
	}

	if len(items) == 0 {
		return // 所有探针均无数据，跳过本次推送
	}

	evt := types.FiveHoleTraversalRealtimeEvent{
		TaskID:        taskID,
		PointID:       pointID,
		Phase:         phase,
		ProbeRealtime: items,
	}
	s.emitAndRecordRealtime(evt)
}

// emitAndRecordRealtime 发射 realtime 事件并录制
func (s *FiveHoleTraversalService) emitAndRecordRealtime(evt types.FiveHoleTraversalRealtimeEvent) {
	s.testManager.EmitRealtime(evt)
	s.realtimeRecorder.Record(evt)
}

// logRealtimeWarn 实时监控专用限频 WARN 日志（同一条消息 10 秒内只打印一次）
// 实时监控 goroutine 单协程访问，无需加锁
func (s *FiveHoleTraversalService) logRealtimeWarn(msg string) {
	now := time.Now()
	if msg == s.lastRealtimeWarnMsg && now.Sub(s.lastRealtimeWarnTime) < 10*time.Second {
		return
	}
	s.lastRealtimeWarnTime = now
	s.lastRealtimeWarnMsg = msg
	slog.Warn(msg)
}

// calculateForProbe 对指定探针执行插值（占位算法，结果 invalid）
func (s *FiveHoleTraversalService) calculateForProbe(probeID string, rawData types.FiveHoleRawData) types.FiveHoleInterpolationResult {
	s.mu.RLock()
	interpolator, ok := s.interpolators[probeID]
	s.mu.RUnlock()
	if !ok || interpolator == nil {
		return types.FiveHoleInterpolationResult{
			Valid:    false,
			ErrorMsg: "探针校准未载入",
		}
	}
	return interpolator.Calculate(rawData)
}

// mapField5H 提取样本切片中指定字段为 float64 切片（用于 OutlierFilteredAvg）
func mapField5H(samples []types.FiveHoleRawData, fn func(types.FiveHoleRawData) float64) []float64 {
	vals := make([]float64, len(samples))
	for i, s := range samples {
		vals[i] = fn(s)
	}
	return vals
}

// CollectDeviceIDs 收集配置中涉及的所有采集设备ID（去重，保留插入顺序）
// 用于 WaitForFreshData 等需要遍历所有涉及设备的场景
func CollectDeviceIDs(config types.FiveHoleTraversalConfig) []string {
	seen := make(map[string]struct{})
	var ids []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, probe := range config.Probes {
		if !probe.Enabled {
			continue
		}
		for _, ch := range probe.ProbeChannels {
			if ch.Enabled {
				add(ch.DeviceID)
			}
		}
		// 探针级 PAtm/TAtm 数据源（device 模式时参与新帧等待）
		if probe.PAtmSource.Mode != types.FiveHoleSourceManual {
			add(probe.PAtmSource.DeviceID)
		}
		if probe.TAtmSource.Mode != types.FiveHoleSourceManual {
			add(probe.TAtmSource.DeviceID)
		}
	}
	return ids
}
