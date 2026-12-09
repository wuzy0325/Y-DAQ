package app

import (
	"context"
	"encoding/json"
	"fmt"
	"golang.org/x/exp/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"yx-daq/internal/calibration"
	"yx-daq/internal/five_hole"
	"yx-daq/internal/logger"
	"yx-daq/internal/manager"
	"yx-daq/internal/pitot"
	"yx-daq/internal/scanner"
	"yx-daq/internal/storage"
	"yx-daq/internal/three_hole"
	"yx-daq/internal/types"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Core 核心业务管理器，持有所有子系统和 *application.Application 引用
type Core struct {
	App               *application.App
	DeviceManager     *manager.DeviceManager
	MotionManager     *manager.MotionControllerManager
	AcquisitionHub    *manager.AcquisitionHub
	CalibService      *calibration.CalibrationService
	ThreeHoleServices map[string]*three_hole.ThreeHoleTraversalService // probe1, probe2
	FiveHoleService   *five_hole.FiveHoleTraversalService              // 五孔单实例管理 1-8 探针
	PitotService      *pitot.PitotTraversalService                     // 皮托管单实例管理 1-8 探针
	ConfigManager     *storage.ConfigManager
	DataStorage       *storage.DataStorageService
	PdfReport         *storage.PdfReportService
	DaqScanner        *scanner.DAQScanner
	publishCtx        context.Context
	publishCancel     context.CancelFunc
	// fiveHoleArrivalCancel 五孔"设备新帧到达"通知的退订函数（Shutdown 时调用）
	fiveHoleArrivalCancel func()
	// pitotArrivalCancel 皮托管"设备新帧到达"通知的退订函数（Shutdown 时调用）
	pitotArrivalCancel func()

	threeHoleMotionMu  sync.Mutex
	fiveHoleMotionMu   sync.Mutex
	pitotMotionMu      sync.Mutex
	dataStorageErrMu   sync.Mutex
	lastDataStorageErr string
}

// NewCore 创建核心业务管理器
func NewCore() *Core {
	ctx, cancel := context.WithCancel(context.Background())
	return &Core{
		DeviceManager:     manager.NewDeviceManager(),
		MotionManager:     manager.NewMotionControllerManager(),
		AcquisitionHub:    manager.NewAcquisitionHub(),
		PdfReport:         storage.NewPdfReportService(),
		DaqScanner:        scanner.NewDAQScanner(),
		ThreeHoleServices: make(map[string]*three_hole.ThreeHoleTraversalService),
		publishCtx:        ctx,
		publishCancel:     cancel,
	}
}

// Startup 初始化所有子系统
func (c *Core) Startup(app *application.App) {
	c.App = app

	configDir := c.getConfigDir()
	c.ConfigManager = storage.NewConfigManager(configDir)
	if err := c.ConfigManager.LoadAll(); err != nil {
		slog.Error("load config failed", "err", err)
	}
	// 应用持久化日志配置（logger.Init 已在 main 启动早期以默认配置完成引导）
	logger.Configure(c.ConfigManager.Logging.Get())

	c.DataStorage = storage.NewDataStorageService(c.GetDataDir())
	// 录制文件按设备拆分命名：DeviceID → 设备名（解析不到时回退 DeviceID）
	c.DataStorage.SetDeviceNameResolver(func(deviceID string) string {
		if p := c.DeviceManager.GetProfileByID(deviceID); p != nil {
			return p.Name
		}
		return ""
	})
	c.DeviceManager.SetDataSink(func(payload types.DataPayload) {
		c.AcquisitionHub.OnData(payload)
		if c.DataStorage.IsRecording() {
			if err := c.DataStorage.HandlePayload(payload); err != nil {
				c.logDataStorageError(err)
			}
		}
	})

	c.DeviceManager.SetConfigStore(c.ConfigManager.Devices)
	c.DeviceManager.SetOnStatusChange(func(statuses []types.DeviceStatus) {
		c.App.Event.Emit("device:status-updated", statuses)
	})
	// 温度校准写入/清除后广播，前端据此刷新 profiles（DeviceView"已校准"徽标等）
	c.DeviceManager.SetOnTempCalibChange(func(deviceID string) {
		c.App.Event.Emit("device:temp-calib-updated", deviceID)
	})
	// 后端主动改写配置（如连接后同步设备 AD 平均次数）后广播，前端重新拉取 profiles
	c.DeviceManager.SetOnProfileChange(func(deviceID string) {
		c.App.Event.Emit("device:profiles-updated", deviceID)
	})
	c.DeviceManager.Init()

	c.MotionManager.SetConfigStore(c.ConfigManager.Motion)
	c.MotionManager.SetOnStatusChange(func(statuses []types.MotionControllerStatus) {
		c.App.Event.Emit("motion:status-updated", statuses)
	})
	c.MotionManager.Init()
	c.initCalibration()
	c.initThreeHole()
	c.initFiveHole()
	c.initPitot()

	// 仅在快照非空、或由非空转为空的边界处推送，避免无设备采集时以 20Hz
	// 反复推送空数组造成前端无谓的响应式刷新与 IPC 开销。
	var lastSnapshotEmpty bool
	c.AcquisitionHub.SetOnSnapshot(func(snapshots []types.DataPayload) {
		if len(snapshots) == 0 {
			if lastSnapshotEmpty {
				return
			}
			lastSnapshotEmpty = true
		} else {
			lastSnapshotEmpty = false
		}
		c.App.Event.Emit("daq:data-snapshot", snapshots)
	})
	go c.AcquisitionHub.StartPublishing(c.publishCtx)

	go c.broadcastMotionStatus()
	go c.broadcastDeviceStatus()
	slog.Info("YX-DAQ application started")
}

// Shutdown 关闭所有子系统，保存配置
func (c *Core) Shutdown() {
	// 取消 publishCtx，通知所有监听协程退出
	// （StartPublishing、broadcastMotionStatus、broadcastDeviceStatus 都监听此 ctx）
	if c.publishCancel != nil {
		c.publishCancel()
		c.publishCancel = nil
	}
	for _, svc := range c.ThreeHoleServices {
		svc.Stop()
		svc.StopRealtimeMonitor()
	}
	if c.FiveHoleService != nil {
		c.FiveHoleService.Stop()
		c.FiveHoleService.StopRealtimeMonitor()
	}
	if c.PitotService != nil {
		c.PitotService.Stop()
		c.PitotService.StopRealtimeMonitor()
	}
	// 退订"设备新帧到达"通知（移除 Hub 中的订阅通道；停止后不再需要唤醒采样循环）
	if c.fiveHoleArrivalCancel != nil {
		c.fiveHoleArrivalCancel()
		c.fiveHoleArrivalCancel = nil
	}
	if c.pitotArrivalCancel != nil {
		c.pitotArrivalCancel()
		c.pitotArrivalCancel = nil
	}
	if c.DataStorage != nil {
		c.DataStorage.StopRecording()
	}
	if c.DeviceManager != nil {
		c.DeviceManager.StopAcquisitionAll()
		// 断开所有设备连接，关闭 TCP 连接并停止接收协程
		for _, p := range c.DeviceManager.GetProfiles() {
			c.DeviceManager.Disconnect(p.ID)
		}
	}
	// 停止运动控制器轮询并断开所有连接
	c.MotionManager.StopPolling()
	for _, p := range c.MotionManager.GetProfiles() {
		c.MotionManager.Disconnect(p.ID)
	}
	// profile 已由各 manager 的 AddProfile/UpdateProfile/RemoveProfile 等方法
	// 内部调用 saveProfiles() 实时持久化，无需在 Shutdown 重复保存。
	slog.Info("YX-DAQ application shutdown")
	logger.Close()
	// 强制退出：Wails v3 在 Windows 下的关闭流程可能因 InvokeSync 嵌套或消息循环
	// 未退出导致 a.Run() 不返回，main() 中的 os.Exit(0) 永远无法执行。
	// 在所有资源清理完毕后直接退出进程，确保不残留。
	os.Exit(0)
}

func (c *Core) initCalibration() {
	c.CalibService = calibration.NewCalibrationService(&CalibrationEventPublisher{app: c.App})
	c.CalibService.SetDataGetter(func(deviceID string, channelIndex int) (float64, bool) {
		return c.DeviceManager.GetChannelValue(deviceID, channelIndex)
	})
	c.CalibService.SetBatchGetter(func(channels []types.ProbeChannelConfig) (map[int]float64, error) {
		result := make(map[int]float64)
		for _, ch := range channels {
			if !ch.Enabled {
				continue
			}
			val, ok := c.AcquisitionHub.GetLatestValue(c.CalibService.GetStatus().TaskID, ch.Channel)
			if ok {
				result[ch.Channel] = val
			}
		}
		return result, nil
	})
	c.CalibService.SetMotionController(func(axis types.AxisName, position float64) error {
		profiles := c.MotionManager.GetProfiles()
		for _, p := range profiles {
			if c.MotionManager.IsConnected(p.ID) {
				return c.MotionManager.MoveTo(p.ID, axis, position)
			}
		}
		return fmt.Errorf("no motion controller connected")
	})
}

func (c *Core) initThreeHole() {
	for _, probeID := range []string{"probe1", "probe2"} {
		svc := c.createThreeHoleService(probeID)
		c.ThreeHoleServices[probeID] = svc
	}
}

// deviceChannelPrecision 返回设备通道配置的采集精度（小数位）。
// 三孔/五孔测试的 CSV 保存与实时录制按此精度落盘，保证文件与界面显示的小数位一致。
// 设备/通道不存在时返回 ok=false，由调用方回退默认精度。
func (c *Core) deviceChannelPrecision(deviceID string, channel int) (int, bool) {
	if deviceID == "" || channel < 0 {
		return 0, false
	}
	p := c.DeviceManager.GetProfileByID(deviceID)
	if p == nil || channel >= len(p.Channels) {
		return 0, false
	}
	return p.Channels[channel].Precision, true
}

// deviceChannelUnit 返回设备通道配置的物理单位（如 Pa/kPa/℃）。
// 皮托管测试据此把采集值换算为公式所需的 Pa / ℃；设备/通道不存在时返回 ok=false。
func (c *Core) deviceChannelUnit(deviceID string, channel int) (string, bool) {
	if deviceID == "" || channel < 0 {
		return "", false
	}
	p := c.DeviceManager.GetProfileByID(deviceID)
	if p == nil || channel >= len(p.Channels) {
		return "", false
	}
	return p.Channels[channel].Unit, true
}

// initFiveHole 初始化五孔移位测试服务（单实例，管理 1-8 探针）
func (c *Core) initFiveHole() {
	svc := five_hole.NewFiveHoleTraversalService(&FiveHoleEventPublisher{app: c.App})

	// 设备通道精度：CSV 保存/实时录制的小数位与界面显示一致
	svc.SetChannelPrecisionGetter(c.deviceChannelPrecision)

	// 多设备批量读取：按 DeviceID 从 AcquisitionHub 获取该设备最新帧，按通道索引取值
	// 返回 (通道值map, 该设备当前帧序号, error)。帧序号（FrameSeq）单调递增，用于判断是否出新帧：
	// 不用墙钟 Timestamp 是因为 Windows 上它约 1ms 一档，同一毫秒内到达的多帧无法区分。
	// channels 为空时（新鲜度探测）直接返回帧序号，跳过 map 分配——该方法按设备出帧速率被高频调用。
	svc.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		if deviceID == "" {
			return nil, 0, nil
		}
		snap, ok := c.AcquisitionHub.GetLatestData(deviceID)
		if !ok {
			return nil, 0, nil
		}
		if len(channels) == 0 {
			return nil, int64(snap.FrameSeq), nil
		}
		result := make(map[int]float64, len(channels))
		for _, wantCh := range channels {
			for i, idx := range snap.ChannelIndices {
				if idx == wantCh && i < len(snap.Channels) {
					result[wantCh] = snap.Channels[i]
					break
				}
			}
		}
		return result, int64(snap.FrameSeq), nil
	})

	// 设备新帧到达通知：五孔采样循环等待"新帧"由 Hub 的信号驱动（而非轮询），
	// 采集设备每入库一帧即立刻采样一次，采样率等于设备出帧速率
	arrivalCh, cancelArrival := c.AcquisitionHub.Subscribe()
	c.fiveHoleArrivalCancel = cancelArrival
	svc.SetDataArrivalSignal(arrivalCh)

	// 每轴独立运动控制（每轴独立 ControllerID）
	svc.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		c.fiveHoleMotionMu.Lock()
		defer c.fiveHoleMotionMu.Unlock()
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.MoveTo(controllerID, axis, position)
		}
		return fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	svc.SetProbeAxisWaiter(func(controllerID string, axis types.AxisName, timeoutMs int) error {
		c.fiveHoleMotionMu.Lock()
		defer c.fiveHoleMotionMu.Unlock()
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.WaitForMotionComplete(controllerID, axis, timeoutMs)
		}
		return fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	// 单轴当前位置获取：用于测试开始前保存初始位置、测试结束后回到初始位置
	// 不持有 fiveHoleMotionMu：该闭包不读 c.* 字段（mover/waiter 闭包持锁是为读 fiveHoleMotionControllerID），
	// 且持锁调用外部函数违反"持锁时不调用外部函数"规范
	svc.SetProbeAxisPositionGetter(func(controllerID string, axis types.AxisName) (float64, error) {
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.GetAxisPosition(controllerID, axis)
		}
		return 0, fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	// 单轴类型获取：用于扇面模式启动前校验 MotionX=线性轴、MotionY=旋转轴
	// 遍历所有 profile 查找匹配的 controllerID + axis，返回 AxisConfig.Kind
	svc.SetAxisKindGetter(func(controllerID string, axis types.AxisName) (types.AxisKind, bool) {
		if controllerID == "" || axis == "" {
			return "", false
		}
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID != controllerID {
				continue
			}
			for _, ax := range profile.Axes {
				if ax.Name == axis {
					return ax.Kind, true
				}
			}
			return "", false
		}
		return "", false
	})

	// 位移机构名获取：用于数据点保存时把 ControllerID 转为用户可读的机构名
	svc.SetControllerNameGetter(func(controllerID string) string {
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID == controllerID {
				return profile.Name
			}
		}
		return ""
	})

	// 单轴最大速度获取：用于耗时预估（移动耗时 = 点位间距离 / 轴最大速度）
	// 未配置速度（MaxSpeed<=0）的轴返回 ok=false，预估时该轴移动耗时按 0 计
	svc.SetAxisSpeedGetter(func(controllerID string, axis types.AxisName) (float64, bool) {
		if controllerID == "" || axis == "" {
			return 0, false
		}
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID != controllerID {
				continue
			}
			for _, ax := range profile.Axes {
				if ax.Name == axis {
					return ax.MaxSpeed, ax.MaxSpeed > 0
				}
			}
			return 0, false
		}
		return 0, false
	})

	// 采集设备出帧周期获取：用于耗时预估（采样耗时 = 采样次数 × 最慢设备出帧周期）
	// 未配置周期（PeriodMs<=0）时返回 0，预估时回退默认 50ms
	svc.SetDevicePeriodGetter(func(deviceID string) int {
		if deviceID == "" {
			return 0
		}
		if profile := c.DeviceManager.GetProfileByID(deviceID); profile != nil {
			return profile.PeriodMs
		}
		return 0
	})

	c.FiveHoleService = svc
}

// ==================== Core 注入 ====================

// initPitot 初始化皮托管移位测试服务（单实例，管理 1-8 探针）
func (c *Core) initPitot() {
	svc := pitot.NewPitotTraversalService(&PitotEventPublisher{app: c.App})

	// 设备通道精度：CSV 保存/实时录制的小数位与界面显示一致
	svc.SetChannelPrecisionGetter(c.deviceChannelPrecision)

	// 设备通道单位：把压力统一换算为 Pa、温度统一换算为 ℃，再交给皮托管公式
	svc.SetChannelUnitGetter(c.deviceChannelUnit)

	// 多设备批量读取：按 DeviceID 从 AcquisitionHub 获取该设备最新帧，按通道索引取值
	svc.SetMultiDeviceBatchGetter(func(deviceID string, channels []int) (map[int]float64, int64, error) {
		if deviceID == "" {
			return nil, 0, nil
		}
		snap, ok := c.AcquisitionHub.GetLatestData(deviceID)
		if !ok {
			return nil, 0, nil
		}
		if len(channels) == 0 {
			return nil, int64(snap.FrameSeq), nil
		}
		result := make(map[int]float64, len(channels))
		for _, wantCh := range channels {
			for i, idx := range snap.ChannelIndices {
				if idx == wantCh && i < len(snap.Channels) {
					result[wantCh] = snap.Channels[i]
					break
				}
			}
		}
		return result, int64(snap.FrameSeq), nil
	})

	// 设备新帧到达通知：采样循环等待"新帧"由 Hub 的信号驱动（而非轮询）
	arrivalCh, cancelArrival := c.AcquisitionHub.Subscribe()
	c.pitotArrivalCancel = cancelArrival
	svc.SetDataArrivalSignal(arrivalCh)

	// 每轴独立运动控制（每轴独立 ControllerID）
	svc.SetProbeAxisMover(func(controllerID string, axis types.AxisName, position float64) error {
		c.pitotMotionMu.Lock()
		defer c.pitotMotionMu.Unlock()
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.MoveTo(controllerID, axis, position)
		}
		return fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	svc.SetProbeAxisWaiter(func(controllerID string, axis types.AxisName, timeoutMs int) error {
		c.pitotMotionMu.Lock()
		defer c.pitotMotionMu.Unlock()
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.WaitForMotionComplete(controllerID, axis, timeoutMs)
		}
		return fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	// 单轴当前位置获取：用于测试开始前保存初始位置、测试结束后回到初始位置
	svc.SetProbeAxisPositionGetter(func(controllerID string, axis types.AxisName) (float64, error) {
		if controllerID != "" && c.MotionManager.IsConnected(controllerID) {
			return c.MotionManager.GetAxisPosition(controllerID, axis)
		}
		return 0, fmt.Errorf("位移机构 %s 未连接", controllerID)
	})

	// 单轴类型获取：扇面模式启动前校验 MotionX=线性轴、MotionY=旋转轴
	svc.SetAxisKindGetter(func(controllerID string, axis types.AxisName) (types.AxisKind, bool) {
		if controllerID == "" || axis == "" {
			return "", false
		}
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID != controllerID {
				continue
			}
			for _, ax := range profile.Axes {
				if ax.Name == axis {
					return ax.Kind, true
				}
			}
			return "", false
		}
		return "", false
	})

	// 位移机构名获取：数据点保存时把 ControllerID 转为用户可读的机构名
	svc.SetControllerNameGetter(func(controllerID string) string {
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID == controllerID {
				return profile.Name
			}
		}
		return ""
	})

	// 单轴最大速度获取：耗时预估（移动耗时 = 点位间距离 / 轴最大速度）
	svc.SetAxisSpeedGetter(func(controllerID string, axis types.AxisName) (float64, bool) {
		if controllerID == "" || axis == "" {
			return 0, false
		}
		for _, profile := range c.MotionManager.GetProfiles() {
			if profile.ID != controllerID {
				continue
			}
			for _, ax := range profile.Axes {
				if ax.Name == axis {
					return ax.MaxSpeed, ax.MaxSpeed > 0
				}
			}
			return 0, false
		}
		return 0, false
	})

	// 采集设备出帧周期获取：耗时预估（采样耗时 = 采样次数 × 最慢设备出帧周期）
	svc.SetDevicePeriodGetter(func(deviceID string) int {
		if deviceID == "" {
			return 0
		}
		if profile := c.DeviceManager.GetProfileByID(deviceID); profile != nil {
			return profile.PeriodMs
		}
		return 0
	})

	c.PitotService = svc
}

// FiveHoleEventPublisher 五孔事件发布器
type FiveHoleEventPublisher struct {
	app *application.App
}

func (p *FiveHoleEventPublisher) EmitProgress(event types.FiveHoleTraversalProgressEvent) {
	p.app.Event.Emit("five-hole:progress", event)
}

func (p *FiveHoleEventPublisher) EmitRealtime(event types.FiveHoleTraversalRealtimeEvent) {
	p.app.Event.Emit("five-hole:realtime", event)
}

func (p *FiveHoleEventPublisher) EmitComplete(event types.FiveHoleTraversalCompleteEvent) {
	p.app.Event.Emit("five-hole:complete", event)
}

func (p *FiveHoleEventPublisher) EmitError(event types.FiveHoleTraversalErrorEvent) {
	p.app.Event.Emit("five-hole:error", event)
}

// getChannelValues 从最新数据快照中读取指定通道值。
// deviceID 为空时跨所有设备查找首个匹配，非空时仅在该设备快照中查找。
func (c *Core) getChannelValues(deviceID string, channels []int) map[int]float64 {
	result := make(map[int]float64, len(channels))
	snapshots := c.AcquisitionHub.GetSnapshot()
	for _, wantCh := range channels {
		for _, snap := range snapshots {
			if deviceID != "" && snap.DeviceID != deviceID {
				continue
			}
			for i, idx := range snap.ChannelIndices {
				if idx == wantCh && i < len(snap.Channels) {
					result[wantCh] = snap.Channels[i]
					break
				}
			}
			if _, found := result[wantCh]; found {
				break
			}
		}
	}
	return result
}

func (c *Core) createThreeHoleService(probeID string) *three_hole.ThreeHoleTraversalService {
	svc := three_hole.NewThreeHoleTraversalService(&ThreeHoleEventPublisher{app: c.App, probeID: probeID})
	// 设备通道精度：CSV 保存/实时录制的小数位与界面显示一致
	svc.SetChannelPrecisionGetter(c.deviceChannelPrecision)
	svc.SetBatchGetter(func(channels []types.ThreeHoleProbeChannelConfig) (map[int]float64, error) {
		config := svc.GetConfig()
		chNums := make([]int, 0, len(channels))
		for _, ch := range channels {
			if ch.Enabled {
				chNums = append(chNums, ch.Channel)
			}
		}
		return c.getChannelValues(config.DeviceID, chNums), nil
	})
	svc.SetMotionController(func(axis types.AxisName, position float64) error {
		c.threeHoleMotionMu.Lock()
		defer c.threeHoleMotionMu.Unlock()
		config := svc.GetConfig()
		mcID := config.MotionControllerID
		if mcID != "" && c.MotionManager.IsConnected(mcID) {
			return c.MotionManager.MoveTo(mcID, axis, position)
		}
		if mcID == "" {
			slog.Warn("三孔测试: 未指定运动控制器，将使用第一个已连接的控制器")
		}
		profiles := c.MotionManager.GetProfiles()
		for _, p := range profiles {
			if c.MotionManager.IsConnected(p.ID) {
				return c.MotionManager.MoveTo(p.ID, axis, position)
			}
		}
		return fmt.Errorf("no motion controller connected")
	})
	svc.SetMotionWaiter(func(axis types.AxisName, timeoutMs int) error {
		c.threeHoleMotionMu.Lock()
		defer c.threeHoleMotionMu.Unlock()
		config := svc.GetConfig()
		mcID := config.MotionControllerID
		if mcID != "" && c.MotionManager.IsConnected(mcID) {
			return c.MotionManager.WaitForMotionComplete(mcID, axis, timeoutMs)
		}
		profiles := c.MotionManager.GetProfiles()
		for _, p := range profiles {
			if c.MotionManager.IsConnected(p.ID) {
				return c.MotionManager.WaitForMotionComplete(p.ID, axis, timeoutMs)
			}
		}
		return fmt.Errorf("no motion controller connected")
	})
	return svc
}

// broadcastStatus 定时推送状态，采用变化检测避免重复推送相同状态。
// get 返回需推送的状态数据，仅在 JSON 序列化结果变化时才 Emit。
func (c *Core) broadcastStatus(interval time.Duration, get func() any, eventName string) {
	defer logger.Recover("status-broadcast")
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastJSON string
	for {
		select {
		case <-c.publishCtx.Done():
			return
		case <-ticker.C:
			data := get()
			curJSON, _ := json.Marshal(data)
			if string(curJSON) == lastJSON {
				continue
			}
			lastJSON = string(curJSON)
			c.App.Event.Emit(eventName, data)
		}
	}
}

// broadcastMotionStatus 定时推送运动控制器状态。
// 仅在状态变化时推送：运动控制器静止时轮询值不变，避免 10Hz
// 重复推送相同状态造成前端 axisUIStates 的无谓响应式刷新。
func (c *Core) broadcastMotionStatus() {
	c.broadcastStatus(
		time.Duration(types.MotionPollIntervalMs)*time.Millisecond,
		func() any { return c.MotionManager.GetCachedStatusAll() },
		"motion:status-updated",
	)
}

// broadcastDeviceStatus 定时推送设备状态，确保前端注册监听后能立即收到初始状态。
// 采用变化检测：仅在状态发生变化时推送，避免每 500ms 重复推送相同状态造成前端
// 无谓刷新。初始状态首次必然变化（lastJSON 为空），故仍能完成初始下发；前端另有
// fetchStatuses() + 800ms 重试作为兜底，状态变化时由 emitStatusChange 实时推送。
func (c *Core) broadcastDeviceStatus() {
	c.broadcastStatus(
		500*time.Millisecond,
		func() any { return c.DeviceManager.GetStatusAll() },
		"device:status-updated",
	)
}

// logDataStorageError 记录录制写入失败：按错误内容去重，避免逐帧刷屏。
// 录制失败若被静默吞掉，用户会看到"录制中"但数据缺行，必须上报日志。
func (c *Core) logDataStorageError(err error) {
	msg := err.Error()
	c.dataStorageErrMu.Lock()
	changed := msg != c.lastDataStorageErr
	c.lastDataStorageErr = msg
	c.dataStorageErrMu.Unlock()
	if changed {
		slog.Error("recording payload failed", "err", err)
	}
}

func (c *Core) getConfigDir() string {
	// 优先使用可执行文件所在目录下的 config 子目录（兼容沙箱环境）
	if exePath, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exePath), "config")
		if logger.TryEnsureDir(candidate) {
			return candidate
		}
	}

	// 回退到系统标准目录
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = filepath.Join(os.TempDir(), "yx-daq-config")
	}
	return filepath.Join(configDir, "yx-daq")
}

// GetDataDir 获取数据存储目录路径
func (c *Core) GetDataDir() string {
	if c.ConfigManager != nil {
		cfg := c.ConfigManager.Storage.Get()
		if cfg.DataSavePath != "" {
			return cfg.DataSavePath
		}
	}

	// 优先使用可执行文件所在目录下的 data 子目录（兼容沙箱环境）
	if exePath, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exePath), "data")
		if logger.TryEnsureDir(candidate) {
			return candidate
		}
	}

	// 回退到系统标准目录
	dataDir, err := os.UserConfigDir()
	if err != nil {
		dataDir = filepath.Join(os.TempDir(), "yx-daq-data")
	}
	return filepath.Join(dataDir, "yx-daq", "data")
}

// GetThreeHoleService 获取指定探针的服务
func (c *Core) GetThreeHoleService(probeID string) *three_hole.ThreeHoleTraversalService {
	return c.ThreeHoleServices[probeID]
}

// CheckThreeHoleMotionConflict 检查指定探针的运动控制器是否被其他正在运行的探针占用
func (c *Core) CheckThreeHoleMotionConflict(probeID string, mcID string) error {
	if mcID == "" {
		return nil
	}
	for id, svc := range c.ThreeHoleServices {
		if id == probeID {
			continue
		}
		otherMcID := svc.GetConfig().MotionControllerID
		if otherMcID == mcID && svc.GetStatus().Status == types.TraversalStatusRunning {
			return fmt.Errorf("运动控制器 %s 正被探针 %s 使用中，不能同时启动", mcID, id)
		}
	}
	return nil
}

// CheckThreeHoleDeviceChannelOverlap 检查同一采集设备上不同探针的通道映射是否冲突
func (c *Core) CheckThreeHoleDeviceChannelOverlap(probeID string, deviceID string, channels []types.ThreeHoleProbeChannelConfig) string {
	if deviceID == "" {
		return ""
	}
	for id, svc := range c.ThreeHoleServices {
		if id == probeID {
			continue
		}
		otherCfg := svc.GetConfig()
		if otherCfg.DeviceID != deviceID {
			continue
		}
		if svc.GetStatus().Status != types.TraversalStatusRunning {
			continue
		}
		myChannels := make(map[int]string)
		for _, ch := range channels {
			if ch.Enabled {
				myChannels[ch.Channel] = string(ch.Role)
			}
		}
		for _, otherCh := range otherCfg.ProbeChannels {
			if !otherCh.Enabled {
				continue
			}
			if myRole, ok := myChannels[otherCh.Channel]; ok && myRole != string(otherCh.Role) {
				return fmt.Sprintf("警告: 采集设备 %s 的通道 %d 被探针 %s 映射为 %s，当前探针映射为 %s，数据可能冲突",
					deviceID, otherCh.Channel, id, string(otherCh.Role), myRole)
			}
		}
	}
	return ""
}

// EmergencyStopWithRetry 急停运动控制器（重试1次）
func (c *Core) EmergencyStopWithRetry(mcID string) {
	if err := c.MotionManager.EmergencyStop(mcID); err != nil {
		slog.Warn("急停失败，重试1次", "mcID", mcID, "err", err)
		time.Sleep(100 * time.Millisecond)
		if err2 := c.MotionManager.EmergencyStop(mcID); err2 != nil {
			slog.Error("急停重试仍失败", "mcID", mcID, "err", err2)
		}
	}
}

// PitotEventPublisher 皮托管事件发布器
type PitotEventPublisher struct {
	app *application.App
}

func (p *PitotEventPublisher) EmitProgress(event types.PitotTraversalProgressEvent) {
	p.app.Event.Emit("pitot:progress", event)
}

func (p *PitotEventPublisher) EmitRealtime(event types.PitotTraversalRealtimeEvent) {
	p.app.Event.Emit("pitot:realtime", event)
}

func (p *PitotEventPublisher) EmitComplete(event types.PitotTraversalCompleteEvent) {
	p.app.Event.Emit("pitot:complete", event)
}

func (p *PitotEventPublisher) EmitError(event types.PitotTraversalErrorEvent) {
	p.app.Event.Emit("pitot:error", event)
}
