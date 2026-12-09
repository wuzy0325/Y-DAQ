package pitot

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/logger"
	"yx-daq/internal/types"
)

// ==================== 服务 ====================

// PitotTraversalService 皮托管移位测试服务
// 支持多探针：每根探针独立 Pt/Ps 通道、P∞/T∞ 数据源与运动轴；
// 实时监控协程（100ms ticker）读所有探针实时数据 + 解析 + 发射 realtime 事件
type PitotTraversalService struct {
	mu sync.RWMutex

	motionCoordinator       *MotionCoordinator
	probeAxisMover          PitotProbeAxisMover
	probeAxisWaiter         PitotProbeAxisWaiter
	probeAxisPositionGetter PitotProbeAxisPositionGetter
	probeAxisKindGetter     PitotAxisKindGetter
	axisSpeedGetter         PitotAxisSpeedGetter
	devicePeriodGetter      PitotDevicePeriodGetter
	controllerNameGetter    PitotControllerNameGetter
	// returnToInitialDone 返回初始位置完成回调（测试用），生产代码应保持 nil
	returnToInitialDone PitotReturnToInitialDoneCallback
	// channelPrecision 设备通道采集精度查询（落盘小数位与界面显示对齐）；未注入时用默认精度
	channelPrecision types.ChannelPrecisionGetter

	calculator       *PitotCalculator
	dataProcessor    *DataProcessor
	eventHandler     *EventHandler
	testManager      *TestManager
	realtimeRecorder *RealtimeRecorder

	// 实时监控相关
	monitorMu      sync.Mutex // 串行化 Start/StopRealtimeMonitor，避免 WaitGroup 复用与 Cancel 竞争
	monitorRunning atomic.Bool
	monitorCtx     context.Context
	monitorCancel  context.CancelFunc
	monitorConfig  types.PitotTraversalConfig
	monitorWg      sync.WaitGroup // 等待监控 goroutine 退出，避免 Stop+Start 快速切换时 race
	// 标记是否正在执行测试，避免监控和测试数据冲突
	testRunning atomic.Bool
	// 实时监控 WARN 日志限频（避免 100ms 刷屏）
	lastRealtimeWarnTime time.Time
	lastRealtimeWarnMsg  string
}

// NewPitotTraversalService 创建皮托管移位测试服务
func NewPitotTraversalService(publisher PitotEventPublisher) *PitotTraversalService {
	testManager := NewTestManager(publisher)
	dataProcessor := NewDataProcessor()
	realtimeRecorder := NewRealtimeRecorder()

	// 占位运动协调器（mover/waiter 为 nil，SetProbeAxisMover/SetProbeAxisWaiter 时重建）
	motionCoordinator := NewMotionCoordinator(nil, nil)

	service := &PitotTraversalService{
		testManager:       testManager,
		dataProcessor:     dataProcessor,
		realtimeRecorder:  realtimeRecorder,
		motionCoordinator: motionCoordinator,
		calculator:        NewPitotCalculator(),
	}

	service.eventHandler = NewEventHandler(testManager)

	// 实时监控 ctx 初始为已取消
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	service.monitorCtx = ctx
	service.monitorCancel = cancel

	return service
}

// SetMultiDeviceBatchGetter 设置多设备批量通道数据获取函数（委托 dataProcessor）
func (s *PitotTraversalService) SetMultiDeviceBatchGetter(getter PitotMultiDeviceBatchGetter) {
	s.dataProcessor.SetBatchGetter(getter)
}

// SetChannelUnitGetter 设置设备通道单位查询（委托 dataProcessor）
// 未注入时按 Pa / ℃ 处理；注入后压力通道自动换算为 Pa、温度通道换算为 ℃
func (s *PitotTraversalService) SetChannelUnitGetter(getter PitotChannelUnitGetter) {
	s.dataProcessor.SetChannelUnitGetter(getter)
}

// SetDataArrivalSignal 设置"设备新帧到达"通知通道（委托 dataProcessor）
// 采样等待新帧由该信号驱动：设备每入库一帧数据即触发一次采样，
// 采样率等于采集设备出帧速率（不再受固定轮询间隔限制）
func (s *PitotTraversalService) SetDataArrivalSignal(ch <-chan struct{}) {
	s.dataProcessor.SetDataArrivalSignal(ch)
}

// SetChannelPrecisionGetter 设置设备通道采集精度查询（可选依赖 Setter 注入）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *PitotTraversalService) SetChannelPrecisionGetter(get types.ChannelPrecisionGetter) {
	s.mu.Lock()
	s.channelPrecision = get
	s.mu.Unlock()
	s.eventHandler.SetChannelPrecisionGetter(get)
}

// SetProbeAxisMover 设置探针单轴运动控制函数（创建 MotionCoordinator 并保存）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *PitotTraversalService) SetProbeAxisMover(mover PitotProbeAxisMover) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisMover = mover
	s.motionCoordinator = NewMotionCoordinator(mover, s.probeAxisWaiter)
}

// SetProbeAxisWaiter 设置探针单轴运动等待函数（更新 MotionCoordinator）
// 注意：仅可在服务初始化阶段（runTestLoop 启动前）调用。
func (s *PitotTraversalService) SetProbeAxisWaiter(waiter PitotProbeAxisWaiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisWaiter = waiter
	s.motionCoordinator = NewMotionCoordinator(s.probeAxisMover, waiter)
}

// SetProbeAxisPositionGetter 设置探针单轴当前位置获取函数
// 用于测试开始前保存初始位置、测试结束后回到初始位置
func (s *PitotTraversalService) SetProbeAxisPositionGetter(getter PitotProbeAxisPositionGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisPositionGetter = getter
}

// SetAxisKindGetter 设置单轴类型获取函数（扇面模式启动前校验轴类型）
func (s *PitotTraversalService) SetAxisKindGetter(getter PitotAxisKindGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeAxisKindGetter = getter
}

// SetAxisSpeedGetter 设置单轴最大速度获取函数（耗时预估）
func (s *PitotTraversalService) SetAxisSpeedGetter(getter PitotAxisSpeedGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.axisSpeedGetter = getter
}

// SetDevicePeriodGetter 设置采集设备出帧周期获取函数（单位 ms，耗时预估）
func (s *PitotTraversalService) SetDevicePeriodGetter(getter PitotDevicePeriodGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devicePeriodGetter = getter
}

// SetControllerNameGetter 设置位移机构名获取函数（数据点保存时 ID → 机构名）
func (s *PitotTraversalService) SetControllerNameGetter(getter PitotControllerNameGetter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.controllerNameGetter = getter
}

// resolveControllerName 把 ControllerID 转为机构名，getter 未设置或未找到时回退到 ID
func (s *PitotTraversalService) resolveControllerName(controllerID string) string {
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
func (s *PitotTraversalService) SetReturnToInitialDoneCallback(cb PitotReturnToInitialDoneCallback) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.returnToInitialDone = cb
}

// ==================== 测试生命周期 ====================

// Start 启动测试
// 校验 config.Validate()、初始化 csvWriters、testManager.Start、go runTestLoop
// 测试开始前若已设置 probeAxisPositionGetter，会保存每根启用探针的 X/Y 轴当前位置作为初始位置，
// 测试循环退出时（自然完成 / 取消 / 致命错误）会尝试把探针移动回初始位置。
func (s *PitotTraversalService) Start(config types.PitotTraversalConfig) (string, error) {
	if err := config.Validate(); err != nil {
		return "", fmt.Errorf("配置验证失败: %w", err)
	}

	// 共用轴位：归一化到各探针（副本），后续流程统一使用
	config = config.ApplySharedMotion()

	// 扇面模式：校验每根启用探针 MotionX=线性轴、MotionY=旋转轴
	if config.Layout.Pattern == types.TraversalPatternFan {
		if err := s.validateFanAxisKinds(config); err != nil {
			return "", fmt.Errorf("扇面轴类型校验失败: %w", err)
		}
	}

	initialPositions := s.captureInitialPositions(config)
	s.testManager.SetTimingEstimate(s.estimateTimingForTest(config, initialPositions))

	s.testRunning.Store(true)

	if err := s.eventHandler.OnTestStart(config); err != nil {
		s.testRunning.Store(false)
		return "", err
	}

	taskID, err := s.testManager.Start(config)
	if err != nil {
		// 回滚 CSV 文件：OnTestStart 已为每个启用探针创建 csvWriter，
		// testManager.Start 失败时测试循环不会启动，需要手动关闭避免空 CSV 残留
		s.eventHandler.CloseCSVWriters()
		s.eventHandler.OnFatalError(fmt.Sprintf("启动测试失败: %v", err))
		s.testRunning.Store(false)
		return "", err
	}

	doneCloseOnce := &sync.Once{}
	go func() {
		defer logger.Recover("pitot-test-loop")
		defer doneCloseOnce.Do(func() {
			s.testManager.CloseDoneCh()
		})
		s.runTestLoop(taskID, config, initialPositions)
	}()

	return taskID, nil
}

// Pause 暂停测试
func (s *PitotTraversalService) Pause() {
	s.testManager.Pause()
}

// Resume 恢复测试
func (s *PitotTraversalService) Resume() {
	s.testManager.Resume()
}

// Stop 停止测试
// 不调用 StopRealtimeMonitor()：让 testRunning=false 后实时监控 goroutine 自动恢复推送
// pitot:realtime 事件，避免用户点击"停止"后界面实时数值不再刷新。
// 资源清理由 Core.Shutdown() 兜底调用 StopRealtimeMonitor() 完成。
func (s *PitotTraversalService) Stop() {
	s.testManager.Stop()

	time.Sleep(100 * time.Millisecond)

	s.testRunning.Store(false)
}

// GetStatus 获取测试状态
func (s *PitotTraversalService) GetStatus() types.PitotTraversalTaskStatus {
	return s.testManager.GetStatus()
}

// GetConfig 获取当前测试配置
func (s *PitotTraversalService) GetConfig() types.PitotTraversalConfig {
	return s.testManager.GetConfig()
}

// ==================== 耗时预估 ====================

// EstimateTiming 预估给定配置的理论总耗时（供界面在未启动时显示"预估总时长"）
// 首点移动距离因当前位置未知按 0 计（实际启动时 Start 会用保存的初始位置重算）
// 配置非法（如布点生成失败）时返回零值，不返回错误——预估属辅助信息，不应阻塞界面
func (s *PitotTraversalService) EstimateTiming(config types.PitotTraversalConfig) types.PitotTraversalTiming {
	config = config.ApplySharedMotion()
	points, err := generatePoints(config)
	if err != nil {
		return types.PitotTraversalTiming{}
	}
	return s.buildTimingEstimator().estimate(config, points, nil)
}

// estimateTimingForTest 测试启动时的预估：用保存的初始位置计算首点移动距离
func (s *PitotTraversalService) estimateTimingForTest(config types.PitotTraversalConfig, initialPositions map[string]types.TraversalPoint) types.PitotTraversalTiming {
	points, err := generatePoints(config)
	if err != nil {
		return types.PitotTraversalTiming{}
	}
	return s.buildTimingEstimator().estimate(config, points, initialPositions)
}

// buildTimingEstimator 组装预估器（拷贝 getter，避免估算期间长期持锁）
func (s *PitotTraversalService) buildTimingEstimator() *timingEstimator {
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
//  4. 采样 config.SamplesPerPoint 次，无采样间隔：由设备推帧驱动
//  5. 每探针 3σ 平均 → PitotRawData → Calculate → DataPoint
//  6. 每探针 csvWriter.AppendPoint + eventHandler.OnDataPointAcquired
//  7. 更新统一进度 +1，发射 progress（phase=completed）
//  8. 检查 Pause/Cancel
//     完成后 eventHandler.OnTestComplete
//     测试循环退出时（自然完成 / 取消 / 致命错误）尝试把所有探针移动回初始位置。
func (s *PitotTraversalService) runTestLoop(taskID string, config types.PitotTraversalConfig, initialPositions map[string]types.TraversalPoint) {
	points, err := generatePoints(config)
	if err != nil {
		s.eventHandler.OnFatalError(fmt.Sprintf("生成布点失败: %v", err))
		return
	}
	totalPoints := len(points)

	s.testManager.EmitProgress(taskID, totalPoints, 0, 0, 0, 0, "starting")

	myGen := s.testManager.testGen.Load()

	// 测试循环退出时（自然完成 / 取消 / 致命错误）必须重置 testRunning，
	// 否则 runRealtimeMonitor 会因 testRunning=true 永远 continue，导致测试完成后画面数据不再更新
	defer func() {
		s.testRunning.Store(false)
		// 自然完成：当前代际未变且状态仍为 running 时标记 completed
		if s.testManager.testGen.Load() == myGen && s.testManager.GetStatus().Status == types.TraversalStatusRunning {
			s.testManager.SetStatus(types.TraversalStatusCompleted)
		}
		s.testManager.StopTiming()
		// 先发射完成事件让 UI 立即收到测试结束信号，再回到初始位置（可能耗时数秒）
		s.eventHandler.OnTestComplete(taskID, s.testManager.GetStatus().Status)
		s.returnToInitialPositions(config, initialPositions)
	}()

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
		if s.testManager.testGen.Load() != myGen {
			return
		}

		for s.testManager.paused.Load() {
			select {
			case <-s.testManager.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}

		s.testManager.mu.Lock()
		s.testManager.status.CurrentPoint = &point
		s.testManager.mu.Unlock()

		for _, idx := range enabledIndices {
			s.testManager.UpdateProbeStatus(config.Probes[idx].ProbeID, "moving", point.X, point.Y)
		}

		// 运动前发射 progress（MoveAllProbesToPoint 会阻塞到运动完成）
		s.testManager.EmitProgress(taskID, totalPoints, completed, s.testManager.GetStatus().Progress, point.X, point.Y, "moving")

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

		if s.testManager.ctx.Err() != nil {
			return
		}

		endDwellPhase := s.testManager.BeginPhase(PhaseDwell)
		s.dwellWithRealtime(taskID, point, config)
		endDwellPhase()

		if s.testManager.ctx.Err() != nil {
			return
		}

		s.testManager.EmitProgress(taskID, totalPoints, completed, s.testManager.GetStatus().Progress, point.X, point.Y, "acquiring")
		endSamplePhase := s.testManager.BeginPhase(PhaseSample)
		probeSamples, canceled := s.samplePoint(taskID, point, config, enabledIndices)
		endSamplePhase()
		if canceled {
			return
		}

		if s.aggregateProbeData(point, config, enabledIndices, probeSamples) {
			return
		}
		s.testManager.AddTimingPoint()

		completed++
		s.testManager.UpdateProgress(completed, totalPoints, &point)

		for _, idx := range enabledIndices {
			s.testManager.UpdateProbeStatus(config.Probes[idx].ProbeID, "completed", point.X, point.Y)
		}

		if s.testManager.ctx.Err() != nil {
			return
		}
	}

	// 全部点位处理完毕：整轮仅此一次 phase=completed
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
// canceled=true 表示测试被取消，调用方应立即返回。
func (s *PitotTraversalService) samplePoint(taskID string, point types.TraversalPoint, config types.PitotTraversalConfig, enabledIndices []int) (probeSamples map[string][]types.PitotRawData, canceled bool) {
	probeSamples = make(map[string][]types.PitotRawData)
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
			if _, err := s.dataProcessor.WaitForFreshData(deviceIDs, lastFrameSeq, 2*time.Second); err != nil {
				if errors.Is(err, ErrDataStagnant) {
					// 设备数据停滞：自动暂停，等待用户恢复后重新采样当前点位
					s.testManager.Pause()
					s.eventHandler.OnTestError(point.ID, fmt.Errorf("点位(%.2f,%.2f) 采集设备数据停滞，已自动暂停，请检查设备后点击恢复: %w", point.X, point.Y, err))
					s.waitForResumeWithRealtime(taskID, point, config)
					if err := s.testManager.CheckCancelled(); err != nil {
						return probeSamples, true
					}
					// 恢复后重新从第一次采样开始当前点位
					probeSamples = make(map[string][]types.PitotRawData)
					lastFrameSeq = nil
					i = -1 // for 循环 i++ 后变为 0
					continue
				}
				s.eventHandler.OnTestError(point.ID, err)
				break
			}
			// 实际基线在下方 ReadAllProbesRawData 返回的 currentSeq 中统一更新
		}

		// 读取所有探针原始数据（PAtm/TAtm 按各探针数据源配置解析）
		rawDatas, currentSeq, err := s.dataProcessor.ReadAllProbesRawData(config.Probes)
		if err != nil {
			// PAtm/TAtm 等读取失败：丢弃本点位已收集的部分样本，避免混入不同 PAtm 上下文导致 3σ 失真
			probeSamples = make(map[string][]types.PitotRawData)
			s.eventHandler.OnTestError(point.ID, err)
			break
		}
		lastFrameSeq = currentSeq

		realtimeItems := make([]types.PitotProbeRealtimeItem, 0, len(enabledIndices))
		for _, idx := range enabledIndices {
			probe := config.Probes[idx]
			rawDataPtr := rawDatas[idx]
			if rawDataPtr == nil {
				continue // 该探针本轮无数据，静默跳过
			}
			rawData := *rawDataPtr
			probeSamples[probe.ProbeID] = append(probeSamples[probe.ProbeID], rawData)

			interp := s.calculator.Calculate(rawData)
			realtimeItems = append(realtimeItems, types.PitotProbeRealtimeItem{
				ProbeID:      probe.ProbeID,
				RawData:      rawData,
				InterpResult: interp,
			})
			s.testManager.UpdateProbeData(probe.ProbeID, &rawData, &interp)
		}

		s.emitAndRecordRealtime(types.PitotTraversalRealtimeEvent{
			TaskID:        taskID,
			PointID:       point.ID,
			Phase:         "acquiring",
			ProbeRealtime: realtimeItems,
		})
		// 不额外 sleep：采样节奏完全由设备推帧决定
	}
	return probeSamples, false
}

// aggregateProbeData 对各探针的采样数据执行落盘。
// 默认（平均模式）：3σ 滤波平均后每点位保存一个数据点；
// 原始数据模式（config.DataMode=raw）：先逐个采样帧保存原始数据及其解析结果（不平均），
// 随后再追加一行 3σ 滤波平均值（SampleCount=采样数），便于与原始帧对比。
func (s *PitotTraversalService) aggregateProbeData(point types.TraversalPoint, config types.PitotTraversalConfig, enabledIndices []int, probeSamples map[string][]types.PitotRawData) (fatalError bool) {
	for _, idx := range enabledIndices {
		probe := config.Probes[idx]
		samples := probeSamples[probe.ProbeID]
		if len(samples) == 0 {
			s.eventHandler.OnTestError(point.ID, fmt.Errorf("探针%s 无有效样本", probe.ProbeID))
			continue
		}

		if config.DataMode == types.PitotDataModeRaw {
			if s.saveRawSamples(point, probe, samples) {
				return true
			}
		}

		if s.appendDataPoint(point, probe.ProbeID, s.buildAvgDataPoint(point, probe, samples)) {
			return true
		}
	}
	return false
}

// buildAvgDataPoint 对采样样本做 3σ 滤波平均后构建数据点（SampleCount=采样数）
func (s *PitotTraversalService) buildAvgDataPoint(point types.TraversalPoint, probe types.PitotProbeConfig, samples []types.PitotRawData) types.PitotTraversalDataPoint {
	avgData := types.PitotRawData{
		Pt:   OutlierFilteredAvg(mapFieldPitot(samples, func(r types.PitotRawData) float64 { return r.Pt })),
		Ps:   OutlierFilteredAvg(mapFieldPitot(samples, func(r types.PitotRawData) float64 { return r.Ps })),
		PAtm: OutlierFilteredAvg(mapFieldPitot(samples, func(r types.PitotRawData) float64 { return r.PAtm })),
		TAtm: OutlierFilteredAvg(mapFieldPitot(samples, func(r types.PitotRawData) float64 { return r.TAtm })),
	}
	interp := s.calculator.Calculate(avgData)
	return s.buildDataPoint(point, probe, avgData, interp, len(samples))
}

// saveRawSamples 原始数据模式：逐个采样帧落盘原始数据 + 各自解析结果（不平均）
func (s *PitotTraversalService) saveRawSamples(point types.TraversalPoint, probe types.PitotProbeConfig, samples []types.PitotRawData) (fatalError bool) {
	for _, sample := range samples {
		interp := s.calculator.Calculate(sample)
		dataPoint := s.buildDataPoint(point, probe, sample, interp, 1)
		if s.appendDataPoint(point, probe.ProbeID, dataPoint) {
			return true
		}
	}
	return false
}

// buildDataPoint 组装单个移位测试数据点（点位/方向机构信息 + 原始数据 + 解析结果）
func (s *PitotTraversalService) buildDataPoint(point types.TraversalPoint, probe types.PitotProbeConfig, rawData types.PitotRawData, interp types.PitotInterpolationResult, sampleCount int) types.PitotTraversalDataPoint {
	return types.PitotTraversalDataPoint{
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
func (s *PitotTraversalService) appendDataPoint(point types.TraversalPoint, probeID string, dataPoint types.PitotTraversalDataPoint) (fatalError bool) {
	if err := s.eventHandler.OnDataPointAcquired(probeID, dataPoint); err != nil {
		slog.Error("处理数据点失败", "probe", probeID, "point", point.ID, "err", err)
		if s.testManager.running.Load() {
			s.testManager.EmitFatalError(fmt.Sprintf("处理数据点失败: %v", err))
		}
		return true
	}
	return false
}

// mapFieldPitot 提取样本切片中指定字段为 float64 切片（用于 OutlierFilteredAvg）
func mapFieldPitot(samples []types.PitotRawData, fn func(types.PitotRawData) float64) []float64 {
	vals := make([]float64, len(samples))
	for i, sample := range samples {
		vals[i] = fn(sample)
	}
	return vals
}

// CollectDeviceIDs 收集配置中涉及的所有采集设备ID（去重，保留插入顺序）
// 用于 WaitForFreshData 等需要遍历所有涉及设备的场景
func CollectDeviceIDs(config types.PitotTraversalConfig) []string {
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
		if probe.PAtmSource.Mode != types.PitotSourceManual {
			add(probe.PAtmSource.DeviceID)
		}
		if probe.TAtmSource.Mode != types.PitotSourceManual {
			add(probe.TAtmSource.DeviceID)
		}
	}
	return ids
}
