import { createPinia, setActivePinia } from 'pinia'
import { describe, it, expect, vi, beforeEach } from 'vitest'

// ---- mock 边界 ----
// pitotTest store 依赖：
//   - @bindings/.../app 的 PitotService
//   - @wailsio/runtime 的 Events.On/Off（经 createWailsEventListener 间接调用）
//   - ../motion 的 useMotionStore（startTest 检查控制器连接）
//   - ../device 的 ensureDevicesAcquiring / useDeviceStore（CSV 通道精度）
//   - ../utils/csv 的 downloadCSV（exportProbeCSV）
type EventsOnFn = (channel: string, handler: (e: any) => void) => () => void
type EventsOffFn = (channel: string) => void

const {
  mockPitotService, mockEventsOn, mockEventsOff, mockMotionStore,
  mockEnsureDevicesAcquiring, mockDeviceStore, mockDownloadCSV, eventHandlers,
} = vi.hoisted(() => ({
  mockPitotService: {
    StartPitotTraversal: vi.fn(),
    PausePitotTraversal: vi.fn(),
    ResumePitotTraversal: vi.fn(),
    StopPitotTraversal: vi.fn(),
    GetPitotTraversalStatus: vi.fn(),
    StartPitotRealtimeMonitor: vi.fn(),
    StopPitotRealtimeMonitor: vi.fn(),
    SelectAndStartPitotRealtimeRecording: vi.fn(),
    StopPitotRealtimeRecording: vi.fn(),
    SavePitotConfig: vi.fn(),
    LoadPitotConfig: vi.fn(),
    EstimatePitotTraversalTiming: vi.fn(),
  },
  mockEventsOn: vi.fn<EventsOnFn>(() => () => {}),
  mockEventsOff: vi.fn<EventsOffFn>(),
  mockMotionStore: { statuses: [] as any[] },
  mockEnsureDevicesAcquiring: vi.fn<(ids: Iterable<string>) => Promise<string[]>>(() => Promise.resolve([])),
  mockDeviceStore: { profiles: [] as any[] },
  mockDownloadCSV: vi.fn<(prefix: string, headers: string[], rows: (string | number)[][]) => void>(),
  eventHandlers: new Map<string, (e: any) => void>(),
}))

vi.mock('@bindings/yx-daq/internal/app', () => ({
  PitotService: mockPitotService,
}))

vi.mock('@wailsio/runtime', () => ({
  Events: { On: mockEventsOn, Off: mockEventsOff },
}))

vi.mock('../motion', () => ({
  useMotionStore: () => mockMotionStore,
}))

vi.mock('../device', () => ({
  ensureDevicesAcquiring: mockEnsureDevicesAcquiring,
  useDeviceStore: () => mockDeviceStore,
}))

vi.mock('../../utils/csv', () => ({
  downloadCSV: mockDownloadCSV,
}))

import { PitotChannelRole, TraversalPattern, AxisName } from '../../api/enums'
import { usePitotTestStore, MAX_PROBES } from '../pitotTest'
import { PITOT_DATA_MODE } from '../pitotTest/types'

describe('stores/pitotTest', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    Object.values(mockPitotService).forEach(fn => fn.mockReset())
    mockPitotService.EstimatePitotTraversalTiming.mockResolvedValue({})
    mockEventsOn.mockClear()
    mockEventsOff.mockClear()
    eventHandlers.clear()
    mockEventsOn.mockImplementation((channel: string, handler: (e: any) => void) => {
      eventHandlers.set(channel, handler)
      return () => {}
    })
    mockMotionStore.statuses = []
    mockEnsureDevicesAcquiring.mockReset()
    mockEnsureDevicesAcquiring.mockResolvedValue([])
    mockDeviceStore.profiles = []
    mockDownloadCSV.mockReset()
  })

  describe('默认配置', () => {
    it('默认 1 根探针，通道为 Pt/Ps，数据模式为平均', () => {
      const store = usePitotTestStore()
      expect(store.config.probes).toHaveLength(1)
      expect(store.config.probes[0].probeId).toBe('probe1')
      expect(store.config.probes[0].probeChannels.map(c => c.role)).toEqual([
        PitotChannelRole.PT, PitotChannelRole.PS,
      ])
      expect(store.config.dataMode).toBe(PITOT_DATA_MODE.AVERAGE)
      expect(store.config.layout.pattern).toBe(TraversalPattern.RECTANGLE)
    })

    it('默认运动轴 X/Y，大气数据源为设备读取', () => {
      const store = usePitotTestStore()
      const probe = store.config.probes[0]
      expect(probe.motionX.axis).toBe(AxisName.X)
      expect(probe.motionY.axis).toBe(AxisName.Y)
      expect(probe.pAtmSource.mode).toBe('device')
      expect(probe.tAtmSource.channel).toBe(17)
    })
  })

  describe('探针增删', () => {
    it('添加探针复用最小未用编号，达到上限后不再增加', () => {
      const store = usePitotTestStore()
      for (let i = 1; i < MAX_PROBES; i++) store.addProbe()
      expect(store.config.probes).toHaveLength(MAX_PROBES)
      store.addProbe()
      expect(store.config.probes).toHaveLength(MAX_PROBES)
      expect(store.config.probes.map(p => p.probeId)).toEqual(
        Array.from({ length: MAX_PROBES }, (_, i) => `probe${i + 1}`),
      )
    })

    it('删除探针后重新连续编号，并迁移完成数据中的 probeId', () => {
      const store = usePitotTestStore()
      store.addProbe()
      store.addProbe()
      store.setCompleteData({
        probe1: [makePoint('probe1', 'pt-0')],
        probe2: [makePoint('probe2', 'pt-1')],
        probe3: [makePoint('probe3', 'pt-2')],
      })
      expect(store.removeProbe('probe2')).toBe(true)
      expect(store.config.probes.map(p => p.probeId)).toEqual(['probe1', 'probe2'])
      expect(Object.keys(store.completeProbeDataPoints ?? {})).toEqual(['probe1', 'probe2'])
      expect(store.completeProbeDataPoints?.probe2[0].probeId).toBe('probe2')
    })

    it('仅剩 1 根时拒绝删除', () => {
      const store = usePitotTestStore()
      expect(store.removeProbe('probe1')).toBe(false)
    })
  })

  describe('启动守卫', () => {
    it('控制器未连接 → 不调用后端，写入 lastError', async () => {
      const store = usePitotTestStore()
      store.config.probes[0].motionX.controllerId = 'c1'
      mockMotionStore.statuses = [{ id: 'c1', status: 'Disconnected' }]
      await store.startTest()
      expect(mockPitotService.StartPitotTraversal).not.toHaveBeenCalled()
      expect(store.lastError).toContain('未连接')
    })

    it('启动成功 → 先确保设备采集，再调用后端并刷新状态', async () => {
      const store = usePitotTestStore()
      mockPitotService.StartPitotTraversal.mockResolvedValue('task-1')
      mockPitotService.GetPitotTraversalStatus.mockResolvedValue({ status: 'running', probeStatuses: [] })
      await store.startTest()
      expect(mockEnsureDevicesAcquiring).toHaveBeenCalledTimes(1)
      expect(mockPitotService.StartPitotTraversal).toHaveBeenCalledTimes(1)
      expect(store.isRunning).toBe(true)
      expect(store.isStarting).toBe(false)
    })

    it('设备自动连接/采集失败 → 不调用后端启动测试', async () => {
      const store = usePitotTestStore()
      mockEnsureDevicesAcquiring.mockResolvedValue(['自动连接设备 d1 失败'])
      await store.startTest()
      expect(mockPitotService.StartPitotTraversal).not.toHaveBeenCalled()
      expect(store.lastError).toContain('自动连接设备 d1 失败')
      expect(store.isStarting).toBe(false)
    })

    it('启动失败 → 写入 lastError 并清理运行态', async () => {
      const store = usePitotTestStore()
      mockPitotService.StartPitotTraversal.mockRejectedValue(new Error('boom'))
      await store.startTest()
      expect(store.lastError).toContain('启动测试失败')
      expect(store.taskStatus).toBeNull()
    })
  })

  describe('事件监听', () => {
    it('realtime/error 事件写入 store', () => {
      const store = usePitotTestStore()
      store.startListening()
      const realtime = {
        taskId: 't', pointId: 'p', probeRealtime: [{
          probeId: 'probe1',
          rawData: { pt: 100, ps: 0, pAtm: 101325, tAtm: 20 },
          interpResult: { valid: true, velocityProbe: 12.5 },
        }],
      }
      eventHandlers.get('pitot:realtime')?.({ data: realtime })
      expect(store.realtime?.probeRealtime[0].interpResult.velocityProbe).toBe(12.5)

      eventHandlers.get('pitot:error')?.({ data: { taskId: 't', error: '采集失败', isFatal: false } })
      expect(store.lastError).toBe('采集失败')
    })

    it('complete 事件缓存每探针数据点', () => {
      const store = usePitotTestStore()
      store.startListening()
      eventHandlers.get('pitot:complete')?.({
        data: { taskId: 't', status: 'completed', probeDataPoints: { probe1: [makePoint('probe1', 'pt-0')] } },
      })
      expect(store.completeProbeDataPoints?.probe1).toHaveLength(1)
    })
  })

  describe('配置持久化', () => {
    it('saveConfig 同时写 localStorage 与后端', () => {
      const store = usePitotTestStore()
      mockPitotService.SavePitotConfig.mockResolvedValue(undefined)
      store.saveConfig()
      expect(localStorage.getItem('pitotTestConfig')).toContain('probe1')
      expect(mockPitotService.SavePitotConfig).toHaveBeenCalledTimes(1)
    })

    it('loadConfig 优先使用后端配置并补全缺失字段', async () => {
      const store = usePitotTestStore()
      mockPitotService.LoadPitotConfig.mockResolvedValue({
        name: '后端配置',
        layout: { pattern: TraversalPattern.RECTANGLE, rectangle: {
          xMin: 0, xMax: 10, yMin: 0, yMax: 10,
          xSteps: [{ start: 0, end: 10, step: 5 }],
          ySteps: [{ start: 0, end: 10, step: 5 }],
        } },
        dwellTimeMs: 100,
        samplesPerPoint: 1,
        motionTimeoutMs: 1000,
        probes: [{
          probeId: 'probe1', enabled: true,
          probeChannels: [
            { name: 'Pt', role: PitotChannelRole.PT, deviceId: 'd1', channel: 0, enabled: true },
            { name: 'Ps', role: PitotChannelRole.PS, deviceId: 'd1', channel: 1, enabled: true },
          ],
          motionX: { controllerId: '', axis: AxisName.X },
          motionY: { controllerId: '', axis: AxisName.Y },
        }],
        savePath: 'C:/tmp',
        saveFileName: 'x',
      })
      await store.loadConfig()
      expect(store.config.name).toBe('后端配置')
      expect(store.config.dataMode).toBe(PITOT_DATA_MODE.AVERAGE)
      expect(store.config.sharedMotion).toBe(false)
      expect(store.config.probes[0].pAtmSource).toBeDefined()
      expect(store.config.probes[0].tAtmSource).toBeDefined()
    })
  })

  describe('CSV 导出', () => {
    it('按探针导出皮托管列与计算模式', () => {
      const store = usePitotTestStore()
      mockDeviceStore.profiles = [{
        id: 'd1',
        channels: [{ precision: 2 }, { precision: 1 }, { precision: 0 }],
      }]
      store.config.probes[0].probeChannels[0].deviceId = 'd1'
      store.config.probes[0].probeChannels[1].deviceId = 'd1'
      store.setCompleteData({ probe1: [makePoint('probe1', 'pt-0')] })

      store.exportProbeCSV('probe1')
      expect(mockDownloadCSV).toHaveBeenCalledTimes(1)
      const [prefix, headers, rows] = mockDownloadCSV.mock.calls[0]
      expect(prefix).toBe('pitot-probe1')
      expect(headers).toContain('Pt(表压)')
      expect(headers).toContain('冲击压Pt-Ps')
      expect(headers).toContain('计算模式')
      expect(rows[0]).toContain('不可压缩')
      expect(rows[0][9]).toBe('100.00')
    })

    it('无数据时不导出', () => {
      const store = usePitotTestStore()
      store.exportProbeCSV('probe1')
      expect(mockDownloadCSV).not.toHaveBeenCalled()
    })
  })

  describe('实时监控', () => {
    it('start/stop 透传到后端', async () => {
      const store = usePitotTestStore()
      mockPitotService.StartPitotRealtimeMonitor.mockResolvedValue(undefined)
      mockPitotService.StopPitotRealtimeMonitor.mockResolvedValue(undefined)
      await store.startRealtimeMonitor()
      await store.stopRealtimeMonitor()
      expect(mockPitotService.StartPitotRealtimeMonitor).toHaveBeenCalled()
      expect(mockPitotService.StopPitotRealtimeMonitor).toHaveBeenCalled()
    })
  })
})

function makePoint(probeId: string, pointId: string) {
  return {
    pointId,
    probeId,
    x: 0,
    y: 0,
    xControllerName: 'c1',
    xAxis: AxisName.X,
    yControllerName: 'c1',
    yAxis: AxisName.Y,
    rawData: { pt: 100, ps: 0, pAtm: 101325, tAtm: 15 },
    interpResult: {
      ptProbe: 100, psProbe: 0, ptAbs: 101425, psAbs: 101325,
      impactPressure: 100, dynamicPressure: 100, density: 1.225, satProbe: 288.15, soundSpeed: 340.3,
      machProbe: 0.1176, velocityProbe: 12.78, compressible: false, valid: true,
    },
    sampleCount: 1,
    timestamp: 1700000000000,
  }
}
