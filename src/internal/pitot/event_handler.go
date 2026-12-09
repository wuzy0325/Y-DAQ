package pitot

import (
	"fmt"
	"sync"

	"golang.org/x/exp/slog"

	"yx-daq/internal/types"
)

// EventHandler 皮托管事件处理器
// 每启用探针一个 csvWriter（map[probeID]*PitotCsvWriter），
// 累积每探针数据点，在 OnTestComplete 时放入 ProbeDataPoints
type EventHandler struct {
	mu              sync.Mutex
	testManager     *TestManager
	csvWriters      map[string]*PitotCsvWriter
	probeDataPoints map[string][]types.PitotTraversalDataPoint
	// channelPrecision 设备通道采集精度查询（用于落盘小数位与界面显示对齐）；未注入时回退默认精度
	channelPrecision types.ChannelPrecisionGetter
}

// NewEventHandler 创建事件处理器
func NewEventHandler(testManager *TestManager) *EventHandler {
	return &EventHandler{
		testManager:     testManager,
		csvWriters:      make(map[string]*PitotCsvWriter),
		probeDataPoints: make(map[string][]types.PitotTraversalDataPoint),
	}
}

// SetChannelPrecisionGetter 注入设备通道精度查询（落盘小数位与界面显示一致）
func (eh *EventHandler) SetChannelPrecisionGetter(get types.ChannelPrecisionGetter) {
	eh.mu.Lock()
	defer eh.mu.Unlock()
	eh.channelPrecision = get
}

// closeWriters 关闭一组 CSV 写入器（在锁外调用，避免持锁做文件 I/O）
func closeWriters(writers map[string]*PitotCsvWriter) {
	for _, w := range writers {
		w.Close()
	}
}

// OnTestStart 处理测试开始事件
// 为每个启用探针创建 csvWriter 并 Initialize(savePath, saveFileName, probeID, pattern, 精度)
// 创建文件在锁外完成；只有 map 交换与精度读取持锁
func (eh *EventHandler) OnTestStart(config types.PitotTraversalConfig) error {
	eh.mu.Lock()
	oldWriters := eh.csvWriters
	precisionGetter := eh.channelPrecision
	eh.csvWriters = make(map[string]*PitotCsvWriter)
	eh.probeDataPoints = make(map[string][]types.PitotTraversalDataPoint)
	eh.mu.Unlock()

	closeWriters(oldWriters)

	newWriters := make(map[string]*PitotCsvWriter, len(config.Probes))
	for _, p := range config.Probes {
		if !p.Enabled {
			continue
		}
		w := NewPitotCsvWriter()
		prec := ResolveProbePrecision(p, precisionGetter)
		if err := w.Initialize(config.SavePath, config.SaveFileName, p.ProbeID, config.Layout.Pattern, prec); err != nil {
			closeWriters(newWriters)
			slog.Error("初始化CSV失败", "probe", p.ProbeID, "err", err)
			eh.testManager.EmitFatalError(fmt.Sprintf("探针%s CSV初始化失败: %v", p.ProbeID, err))
			return err
		}
		newWriters[p.ProbeID] = w
	}

	eh.mu.Lock()
	eh.csvWriters = newWriters
	eh.mu.Unlock()
	return nil
}

// OnTestComplete 处理测试完成事件
// 关闭所有 csvWriter，发射 complete 事件（含 ProbeDataPoints map）
func (eh *EventHandler) OnTestComplete(taskID string, status types.TraversalTestStatus) {
	eh.mu.Lock()
	writers := eh.csvWriters
	probeDataPoints := eh.probeDataPoints
	eh.csvWriters = make(map[string]*PitotCsvWriter)
	eh.probeDataPoints = make(map[string][]types.PitotTraversalDataPoint)
	eh.mu.Unlock()

	closeWriters(writers)
	eh.testManager.EmitComplete(taskID, status, probeDataPoints)
}

// CloseCSVWriters 关闭所有 csvWriter 并清空累积数据点（不发射 complete 事件）
// 用于测试启动失败时的回滚，避免空 CSV 文件残留与状态泄漏
func (eh *EventHandler) CloseCSVWriters() {
	eh.mu.Lock()
	writers := eh.csvWriters
	eh.csvWriters = make(map[string]*PitotCsvWriter)
	eh.probeDataPoints = make(map[string][]types.PitotTraversalDataPoint)
	eh.mu.Unlock()

	closeWriters(writers)
}

// OnTestError 处理测试错误事件（单点位错误，不中断测试）
func (eh *EventHandler) OnTestError(pointID string, err error) {
	if !eh.testManager.running.Load() {
		return
	}

	errorMsg := fmt.Sprintf("点位 %s 测试失败: %v", pointID, err)
	slog.Error(errorMsg, "point", pointID, "err", err)
	eh.testManager.EmitPointError(errorMsg)
	// 继续下一个点位，不中断测试
}

// OnFatalError 处理致命错误事件
func (eh *EventHandler) OnFatalError(errMsg string) {
	eh.testManager.EmitFatalError(errMsg)
}

// OnDataPointAcquired 处理数据点采集完成事件
// 写入对应探针的 csvWriter，并累积到 probeDataPoints；
// 文件写入在锁外完成，错误事件也在锁外发射
func (eh *EventHandler) OnDataPointAcquired(probeID string, dataPoint types.PitotTraversalDataPoint) error {
	eh.mu.Lock()
	w, ok := eh.csvWriters[probeID]
	eh.mu.Unlock()
	if !ok {
		return fmt.Errorf("探针%s 的 csvWriter 不存在", probeID)
	}

	if err := w.AppendPoint(dataPoint); err != nil {
		slog.Error("写入CSV数据点失败", "probe", probeID, "point", dataPoint.PointID, "err", err)
		eh.testManager.EmitPointError(fmt.Sprintf("探针%s 写入CSV失败: %v", probeID, err))
	}

	eh.mu.Lock()
	// 只累计仍属于当前测试代次的写入器，避免写入已完成测试的旧 map
	if current, exists := eh.csvWriters[probeID]; exists && current == w {
		eh.probeDataPoints[probeID] = append(eh.probeDataPoints[probeID], dataPoint)
	}
	eh.mu.Unlock()
	return nil
}
