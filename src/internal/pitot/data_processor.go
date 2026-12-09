package pitot

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/types"
)

// dataArrivalPollInterval 未注入"新帧到达"通知时的兜底轮询间隔（避免忙等）
const dataArrivalPollInterval = 20 * time.Millisecond

// DataProcessor 皮托管数据处理器
// 负责多探针并行采集（每通道独立 DeviceID）+ 3σ 滤波 + 大气数据源解析
type DataProcessor struct {
	batchGetter  PitotMultiDeviceBatchGetter
	unitGetter   PitotChannelUnitGetter
	dataArrival  <-chan struct{} // 设备新帧到达通知（nil = 未注入，WaitForFreshData 退化为轮询）
	noDataWarned atomic.Bool     // 数据缺失时仅首次打 WARN，恢复后重置
}

// NewDataProcessor 创建数据处理器
func NewDataProcessor() *DataProcessor {
	return &DataProcessor{}
}

// SetBatchGetter 设置批量数据获取函数
func (dp *DataProcessor) SetBatchGetter(getter PitotMultiDeviceBatchGetter) {
	dp.batchGetter = getter
}

// SetChannelUnitGetter 设置设备通道单位查询（用于把采集值换算为 Pa / ℃）
// 未注入或未命中通道时按 Pa / ℃ 处理（兼容模拟设备与旧配置）
func (dp *DataProcessor) SetChannelUnitGetter(getter PitotChannelUnitGetter) {
	dp.unitGetter = getter
}

// channelUnit 返回设备通道单位，未知时返回空字符串
func (dp *DataProcessor) channelUnit(deviceID string, channel int) string {
	if dp.unitGetter == nil {
		return ""
	}
	unit, _ := dp.unitGetter(deviceID, channel)
	return unit
}

// SetDataArrivalSignal 注入"设备新帧到达"通知通道（由采集链路在每帧数据入库后投递信号）。
// 注入后 WaitForFreshData 变为事件驱动：收到信号立即复查最新时间戳，采样节奏等于
// 采集设备出帧速率；传 nil 时退化为固定间隔轮询。
// 注意：仅可在测试启动前调用（与 SetBatchGetter 相同约束）。
func (dp *DataProcessor) SetDataArrivalSignal(ch <-chan struct{}) {
	dp.dataArrival = ch
}

// ReadAllProbesRawData 读取所有启用探针的原始数据
//   - 各探针 Pt/Ps 按设备分组并行读取
//   - 各探针 PAtm/TAtm 按其数据源配置解析：device=设备读取（按探针独立）/ manual=手动固定值
//   - 不做新帧过滤：新帧等待由调用方在采样前用 WaitForFreshData 完成
//   - 返回本次读取到的各设备帧序号，供下次 WaitForFreshData 作为基线
func (dp *DataProcessor) ReadAllProbesRawData(
	probes []types.PitotProbeConfig,
) ([]*types.PitotRawData, map[string]int64, error) {
	if dp.batchGetter == nil {
		return nil, nil, fmt.Errorf("批量数据读取器未设置")
	}

	currentTimestamps := make(map[string]int64)

	results := make([]*types.PitotRawData, len(probes))
	var mu sync.Mutex
	var wg sync.WaitGroup
	var atmErrs []error
	var probeErrs []error

	for i, probe := range probes {
		if !probe.Enabled {
			continue
		}
		wg.Add(1)
		go func(idx int, p types.PitotProbeConfig) {
			defer wg.Done()
			rawData, probeTimestamps, readErr := dp.readProbeRawData(p)
			if readErr != nil {
				mu.Lock()
				probeErrs = append(probeErrs, readErr)
				mu.Unlock()
				return
			}
			if rawData == nil {
				return // 数据缺失，静默跳过（WARN 已在 readProbeRawData 内限频）
			}
			pAtmVal, pAtmErr := dp.resolveAtmSource(p.ProbeID, "大气压", p.PAtmSource, probeTimestamps)
			tAtmVal, tAtmErr := dp.resolveAtmSource(p.ProbeID, "气流温度", p.TAtmSource, probeTimestamps)
			rawData.PAtm = pAtmVal
			rawData.TAtm = tAtmVal
			mu.Lock()
			results[idx] = rawData
			for did, ts := range probeTimestamps {
				if existing, ok := currentTimestamps[did]; !ok || ts > existing {
					currentTimestamps[did] = ts
				}
			}
			if pAtmErr != nil || tAtmErr != nil {
				atmErrs = append(atmErrs, errors.Join(pAtmErr, tAtmErr))
			}
			mu.Unlock()
		}(i, probe)
	}

	wg.Wait()
	// PAtm/TAtm 读取失败时回传 err，但 results 仍填充完整 Pt/Ps 数据：
	//   - samplePoint: err 视为致命，丢弃 probeSamples + break，由下轮 WaitForFreshData 触发自动暂停
	//   - emitRealtimeForAllProbes: 限频 WARN，仍用 results 推送（实现"谁配置谁更新"）
	// 通道单位换算失败同样视为错误（避免把 kPa 当 Pa 计算出错误流速）
	return results, currentTimestamps, errors.Join(append(atmErrs, probeErrs...)...)
}

// resolveAtmSource 解析单探针的大气压/气流温度数据源
//   - manual：直接返回手动值
//   - device：读取指定设备通道，成功时把该设备帧序号记入 probeTimestamps（供新帧去重）
//     未配置设备（DeviceID 为空）返回 0 不报错（实时监控阶段容忍未配置）
func (dp *DataProcessor) resolveAtmSource(probeID, name string, src types.PitotAtmSource, probeTimestamps map[string]int64) (float64, error) {
	if src.Mode == types.PitotSourceManual {
		return src.ManualValue, nil
	}
	// device 模式（Mode 为空视为 device，兼容旧配置缺省值）
	if src.DeviceID == "" {
		return 0, nil
	}
	val, seq, err := dp.readSingleChannel(src.DeviceID, src.Channel)
	if err != nil {
		return 0, fmt.Errorf("探针%s的%s读取失败: %w", probeID, name, err)
	}
	// 按设备通道单位换算：大气压 → Pa，气流温度 → ℃
	switch name {
	case "大气压":
		val, err = pressureToPa(val, dp.channelUnit(src.DeviceID, src.Channel))
	case "气流温度":
		val, err = temperatureToCelsius(val, dp.channelUnit(src.DeviceID, src.Channel))
	}
	if err != nil {
		return 0, fmt.Errorf("探针%s的%s单位换算失败: %w", probeID, name, err)
	}
	if probeTimestamps != nil {
		if existing, ok := probeTimestamps[src.DeviceID]; !ok || seq > existing {
			probeTimestamps[src.DeviceID] = seq
		}
	}
	return val, nil
}

// WaitForFreshData 等待所有指定设备产生新帧（帧序号严格大于 lastFrameSeq[did]）
// 由"设备新帧到达"通知驱动（事件驱动，无固定采样间隔）：任一设备入库新帧即立刻复查，
// 因此采样节奏等于设备出帧节奏；未注入通知时按 dataArrivalPollInterval 轮询兜底。
// 超时返回 ErrDataStagnant，由调用方决定暂停或重试；超时以调用时刻起算，
// 保证"某设备长时间无新帧"能被及时识别。
func (dp *DataProcessor) WaitForFreshData(
	deviceIDs []string,
	lastFrameSeq map[string]int64,
	timeout time.Duration,
) (map[string]int64, error) {
	if dp.batchGetter == nil {
		return nil, fmt.Errorf("批量数据读取器未设置")
	}

	var ticker *time.Ticker
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()
	var pollC <-chan time.Time
	if dp.dataArrival == nil {
		ticker = time.NewTicker(dataArrivalPollInterval)
		pollC = ticker.C
	}

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		currentSeq, allFresh, err := dp.readFreshness(deviceIDs, lastFrameSeq)
		if err != nil {
			return nil, err
		}
		if allFresh {
			return currentSeq, nil
		}

		select {
		case <-dp.dataArrival:
		case <-pollC:
		case <-deadline.C:
			return nil, ErrDataStagnant
		}
	}
}

// readFreshness 读取各设备当前帧序号，并判断是否全部产生了新帧（严格大于 lastFrameSeq）
func (dp *DataProcessor) readFreshness(deviceIDs []string, lastFrameSeq map[string]int64) (map[string]int64, bool, error) {
	allFresh := true
	currentSeq := make(map[string]int64)
	for _, did := range deviceIDs {
		if did == "" {
			continue
		}
		// 空通道列表：只取帧序号，不读取通道数值（避免热路径上的 map 分配与拷贝）
		_, seq, err := dp.batchGetter(did, nil)
		if err != nil {
			return nil, false, err
		}
		currentSeq[did] = seq
		if last, existed := lastFrameSeq[did]; !existed || seq <= last {
			allFresh = false
		}
	}
	return currentSeq, allFresh, nil
}

// readSingleChannel 读取单通道，返回 (数值, 该设备当前帧序号, error)
func (dp *DataProcessor) readSingleChannel(deviceID string, channel int) (float64, int64, error) {
	values, seq, err := dp.batchGetter(deviceID, []int{channel})
	if err != nil {
		return 0, 0, err
	}
	val, ok := values[channel]
	if !ok {
		return 0, 0, fmt.Errorf("通道 %d 无数据", channel)
	}
	return val, seq, nil
}

// readProbeRawData 读取单根探针的 Pt/Ps（不含 PAtm/TAtm），并换算为 Pa
// 数据缺失时返回 nil，仅首次打 WARN，恢复后重置告警标记
func (dp *DataProcessor) readProbeRawData(probe types.PitotProbeConfig) (*types.PitotRawData, map[string]int64, error) {
	// 按设备分组通道，减少调用次数
	deviceChannels := make(map[string][]int)
	roleToChannel := make(map[types.PitotChannelRole]int)
	roleToDevice := make(map[types.PitotChannelRole]string)

	for _, ch := range probe.ProbeChannels {
		if !ch.Enabled {
			continue
		}
		deviceChannels[ch.DeviceID] = append(deviceChannels[ch.DeviceID], ch.Channel)
		roleToChannel[ch.Role] = ch.Channel
		roleToDevice[ch.Role] = ch.DeviceID
	}

	var mu sync.Mutex
	deviceValues := make(map[string]map[int]float64)
	deviceTimestamps := make(map[string]int64)
	var wg sync.WaitGroup
	errChan := make(chan error, len(deviceChannels))

	for deviceID, channels := range deviceChannels {
		wg.Add(1)
		go func(did string, chs []int) {
			defer wg.Done()
			vals, ts, err := dp.batchGetter(did, chs)
			if err != nil {
				errChan <- err
				return
			}
			mu.Lock()
			deviceValues[did] = vals
			deviceTimestamps[did] = ts
			mu.Unlock()
		}(deviceID, channels)
	}

	wg.Wait()
	close(errChan)
	for err := range errChan {
		_ = err // batchGetter 错误已由调用方处理
	}

	getValue := func(role types.PitotChannelRole) (float64, bool) {
		ch, ok := roleToChannel[role]
		if !ok {
			return 0, false
		}
		did := roleToDevice[role]
		vals, ok := deviceValues[did]
		if !ok {
			return 0, false
		}
		v, ok := vals[ch]
		return v, ok
	}

	var rawData types.PitotRawData
	gotPt, gotPs := false, false
	missingChannels := make([]string, 0, 2)

	readPressure := func(role types.PitotChannelRole) (float64, bool, error) {
		raw, ok := getValue(role)
		if !ok {
			return 0, false, nil
		}
		pa, err := pressureToPa(raw, dp.channelUnit(roleToDevice[role], roleToChannel[role]))
		if err != nil {
			return 0, false, fmt.Errorf("探针%s的通道%s换算失败: %w", probe.ProbeID, role, err)
		}
		return pa, true, nil
	}

	var err error
	if rawData.Pt, gotPt, err = readPressure(types.RolePitot_Pt); err != nil {
		return nil, nil, err
	}
	if !gotPt {
		missingChannels = append(missingChannels, "Pt")
	}
	if rawData.Ps, gotPs, err = readPressure(types.RolePitot_Ps); err != nil {
		return nil, nil, err
	}
	if !gotPs {
		missingChannels = append(missingChannels, "Ps")
	}

	if !gotPt || !gotPs {
		if dp.noDataWarned.CompareAndSwap(false, true) {
			slog.Warn("皮托管通道数据缺失（后续帧静默跳过，设备就绪后自动恢复）",
				"probeId", probe.ProbeID, "missing", missingChannels)
		}
		return nil, nil, nil
	}

	dp.noDataWarned.Store(false)
	return &rawData, deviceTimestamps, nil
}

// OutlierFilteredAvg 3σ 滤波后取均值
func OutlierFilteredAvg(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	if len(values) == 1 {
		return values[0]
	}

	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))

	var sqSum float64
	for _, v := range values {
		diff := v - mean
		sqSum += diff * diff
	}
	stdDev := math.Sqrt(sqSum / float64(len(values)))

	if stdDev == 0 {
		return mean
	}
	var filtered []float64
	for _, v := range values {
		if math.Abs(v-mean) <= 3*stdDev {
			filtered = append(filtered, v)
		}
	}
	if len(filtered) == 0 {
		return mean
	}

	filteredSum := 0.0
	for _, v := range filtered {
		filteredSum += v
	}
	return filteredSum / float64(len(filtered))
}
