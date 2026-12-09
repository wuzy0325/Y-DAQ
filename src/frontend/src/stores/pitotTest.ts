import { ref, computed, watch } from 'vue'
import { defineStore } from 'pinia'
import { PitotService } from '@bindings/yx-daq/internal/app'
import {
  PitotChannelRole,
  TraversalPattern,
  AxisName,
} from '../api/enums'
import { downloadCSV } from '../utils/csv'
import { createWailsEventListener } from '../utils/wailsEvents'
import { WRITE_PRECISION, pitotProbePrecision } from '../utils/writePrecision'
import { ensureDevicesAcquiring as ensureDevicesAcquiringByIds, useDeviceStore } from './device'
import { useMotionStore } from './motion'
import { ATM_SOURCE_MODE, PITOT_DATA_MODE } from './pitotTest/types'
import type {
  PitotTraversalConfig,
  PitotProbeConfig,
  PitotProbeChannelConfig,
  PitotAtmSource,
  PitotTraversalTaskStatus,
  PitotTraversalProgressEvent,
  PitotTraversalRealtimeEvent,
  PitotTraversalCompleteEvent,
  PitotTraversalErrorEvent,
  PitotTraversalDataPoint,
  PitotTraversalTiming,
} from './pitotTest/types'

// ==================== 默认配置构造 ====================

/** 最大探针数（与后端 Validate() enabledCount > 8 拒绝逻辑保持一致） */
export const MAX_PROBES = 8

function probeIdFor(n: number): string {
  return `probe${n}`
}

/** 找出当前未使用的最小探针序号（1-based） */
function nextProbeNumber(existingIds: string[]): number {
  const used = new Set(existingIds)
  for (let n = 1; n <= MAX_PROBES; n++) {
    if (!used.has(probeIdFor(n))) return n
  }
  return MAX_PROBES + 1
}

function defaultProbeChannels(): PitotProbeChannelConfig[] {
  return [
    { name: 'Pt', role: PitotChannelRole.PT, deviceId: '', channel: 0, enabled: true },
    { name: 'Ps', role: PitotChannelRole.PS, deviceId: '', channel: 1, enabled: true },
  ]
}

/** 默认大气压/气流温度数据源（设备读取模式，待用户选择设备通道） */
function defaultAtmSource(channel: number): PitotAtmSource {
  return { mode: ATM_SOURCE_MODE.DEVICE, deviceId: '', channel, manualValue: 0 }
}

function defaultProbe(probeId: string): PitotProbeConfig {
  return {
    probeId,
    enabled: true,
    probeChannels: defaultProbeChannels(),
    motionX: { controllerId: '', axis: AxisName.X },
    motionY: { controllerId: '', axis: AxisName.Y },
    pAtmSource: defaultAtmSource(16),
    tAtmSource: defaultAtmSource(17),
  }
}

function defaultConfig(): PitotTraversalConfig {
  return {
    name: `皮托管移位测试-${new Date().toLocaleDateString()}`,
    layout: {
      pattern: TraversalPattern.RECTANGLE,
      rectangle: {
        xMin: -20, xMax: 20, yMin: -20, yMax: 20,
        xSteps: [{ start: -20, end: 20, step: 5 }],
        ySteps: [{ start: -20, end: 20, step: 5 }],
        xAxis: AxisName.X,
        yAxis: AxisName.Y,
      },
      line: { axis: AxisName.X, start: -20, end: 20, step: 5, fixed: 0 },
      fan: {
        rSteps: [{ start: 0, end: 20, step: 5 }],
        thetaSteps: [{ start: 0, end: 90, step: 15 }],
        rAxis: AxisName.X,
        thetaAxis: AxisName.U,
      },
    },
    dwellTimeMs: 2000,
    samplesPerPoint: 10,
    motionTimeoutMs: 30000,
    dataMode: PITOT_DATA_MODE.AVERAGE,
    sharedMotion: false,
    sharedMotionX: { controllerId: '', axis: AxisName.X },
    sharedMotionY: { controllerId: '', axis: AxisName.Y },
    probes: [defaultProbe(probeIdFor(1))],
    savePath: '',
    saveFileName: `PitotTraversal-${new Date().toISOString().slice(0, 10)}`,
  }
}

/** UnixMilli 时间戳 → 可读时间（本地时区，毫秒精度） */
function formatTimestamp(ms: number): string {
  if (!ms || ms <= 0) return ''
  const d = new Date(ms)
  const pad = (n: number, width = 2) => n.toString().padStart(width, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} `
    + `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`
}

// ==================== Store ====================

export const usePitotTestStore = defineStore('pitotTest', () => {
  // 状态
  const taskStatus = ref<PitotTraversalTaskStatus | null>(null)
  const progress = ref<PitotTraversalProgressEvent | null>(null)
  const realtime = ref<PitotTraversalRealtimeEvent | null>(null)
  const isRunning = computed(() => taskStatus.value?.status === 'running' || taskStatus.value?.status === 'paused')
  const isPaused = computed(() => taskStatus.value?.status === 'paused')
  const lastError = ref<string>('')
  // 启动请求在途标记：StartPitotTraversal 返回前 isRunning 仍为 false，
  // 此窗口内必须禁止增删探针（否则重编号会与已启动的后端任务错位）
  const isStarting = ref(false)

  const configStorageKey = 'pitotTestConfig'

  const config = ref<PitotTraversalConfig>(defaultConfig())
  // 完成事件返回的每探针数据点，供 CSV 导出使用
  const completeProbeDataPoints = ref<Record<string, PitotTraversalDataPoint[]> | null>(null)

  const statusText = computed(() => {
    if (!taskStatus.value) return '未启动'
    const map: Record<string, string> = {
      idle: '空闲', running: '运行中', paused: '已暂停',
      completed: '已完成', error: '错误',
    }
    return map[taskStatus.value.status] || taskStatus.value.status
  })

  const enabledProbes = computed(() => config.value.probes.filter(p => p.enabled))
  /** 探针数上限（暴露给 View 作 :disabled 判断） */
  const maxProbes = MAX_PROBES

  // ==================== 耗时预估 vs 实际 ====================

  const timingPreview = ref<PitotTraversalTiming | null>(null)
  const progressReceivedAt = ref(0)
  const tickNow = ref(Date.now())
  let tickTimer: ReturnType<typeof setInterval> | undefined
  let previewTimer: ReturnType<typeof setTimeout> | undefined

  const timing = computed<PitotTraversalTiming | null>(
    () => progress.value?.timing ?? timingPreview.value ?? null,
  )

  const liveElapsedMs = computed(() => {
    const base = progress.value?.timing?.actualElapsedMs ?? timingPreview.value?.actualElapsedMs ?? 0
    const anchor = progressReceivedAt.value
    if (!isRunning.value || isPaused.value || anchor === 0) return base
    return base + Math.max(0, tickNow.value - anchor)
  })

  watch(isRunning, (running) => {
    if (running) {
      if (!tickTimer) tickTimer = setInterval(() => { tickNow.value = Date.now() }, 500)
    } else if (tickTimer) {
      clearInterval(tickTimer)
      tickTimer = undefined
    }
  }, { immediate: true })

  watch([isRunning, isPaused], () => {
    progressReceivedAt.value = Date.now()
    tickNow.value = Date.now()
  })

  async function refreshTimingPreview() {
    if (isRunning.value) return
    try {
      const estimate = await PitotService.EstimatePitotTraversalTiming(config.value as any)
      timingPreview.value = (estimate as PitotTraversalTiming) ?? null
    } catch (e) {
      console.warn('预估皮托管测试耗时失败:', e)
    }
  }

  function scheduleTimingPreview() {
    if (isRunning.value) return
    if (previewTimer) clearTimeout(previewTimer)
    previewTimer = setTimeout(() => { void refreshTimingPreview() }, 400)
  }

  watch(config, scheduleTimingPreview, { deep: true })

  // ==================== 探针增删 ====================

  function addProbe() {
    if (isRunning.value || isStarting.value) return
    if (config.value.probes.length >= MAX_PROBES) return
    const next = nextProbeNumber(config.value.probes.map(p => p.probeId))
    config.value.probes.push(defaultProbe(probeIdFor(next)))
  }

  /** 删除指定探针，剩余探针按列表顺序重新连续编号 */
  function removeProbe(probeId: string): boolean {
    if (isRunning.value || isStarting.value) return false
    if (config.value.probes.length <= 1) return false
    const idx = config.value.probes.findIndex(p => p.probeId === probeId)
    if (idx < 0) return false
    config.value.probes.splice(idx, 1)
    renumberProbes()
    return true
  }

  /** 将探针按列表顺序重编号为 probe1..probeN，并迁移实时/状态/完成数据中的 probeId */
  function renumberProbes() {
    const oldIds = config.value.probes.map(p => p.probeId)
    const newIds = oldIds.map((_, i) => probeIdFor(i + 1))
    config.value.probes.forEach((probe, i) => {
      probe.probeId = newIds[i]
    })

    const idMap = new Map<string, string>()
    newIds.forEach((newId, i) => idMap.set(oldIds[i], newId))

    if (realtime.value) {
      realtime.value = {
        ...realtime.value,
        probeRealtime: realtime.value.probeRealtime
          .filter(item => idMap.has(item.probeId))
          .map(item => ({ ...item, probeId: idMap.get(item.probeId)! })),
      }
    }
    if (taskStatus.value) {
      taskStatus.value = {
        ...taskStatus.value,
        probeStatuses: (taskStatus.value.probeStatuses ?? [])
          .filter(ps => idMap.has(ps.probeId))
          .map(ps => ({ ...ps, probeId: idMap.get(ps.probeId)! })),
      }
    }
    if (completeProbeDataPoints.value) {
      const oldPoints = completeProbeDataPoints.value
      const remapped: Record<string, PitotTraversalDataPoint[]> = {}
      newIds.forEach((newId, i) => {
        const points = oldPoints[oldIds[i]]
        if (points) remapped[newId] = points.map(p => ({ ...p, probeId: newId }))
      })
      completeProbeDataPoints.value = remapped
    }
  }

  // ==================== API 调用 ====================

  // 确保所有涉及到的采集设备都已连接并启动采集
  async function ensureDevicesAcquiring() {
    const deviceIds = new Set<string>()
    for (const probe of config.value.probes) {
      if (!probe.enabled) continue
      for (const ch of probe.probeChannels) {
        if (ch.enabled && ch.deviceId) deviceIds.add(ch.deviceId)
      }
      if (probe.pAtmSource?.mode === ATM_SOURCE_MODE.DEVICE && probe.pAtmSource.deviceId) {
        deviceIds.add(probe.pAtmSource.deviceId)
      }
      if (probe.tAtmSource?.mode === ATM_SOURCE_MODE.DEVICE && probe.tAtmSource.deviceId) {
        deviceIds.add(probe.tAtmSource.deviceId)
      }
    }
    const errs = await ensureDevicesAcquiringByIds(deviceIds)
    for (const e of errs) lastError.value = e
  }

  function resetRuntimeState() {
    taskStatus.value = null
    realtime.value = null
    progress.value = null
  }

  async function startTest() {
    if (isRunning.value || isStarting.value) return
    if (taskStatus.value?.status === 'running' || taskStatus.value?.status === 'paused') {
      lastError.value = '请先停止当前正在运行的测试'
      return
    }
    // 检查位移机构连接状态：共用轴位模式检查全局轴位，否则检查每探针轴位
    const motionStore = useMotionStore()
    const axisMaps = config.value.sharedMotion
      ? [{ label: '共用轴位X方向', map: config.value.sharedMotionX }, { label: '共用轴位Y方向', map: config.value.sharedMotionY }]
      : enabledProbes.value.flatMap(probe =>
          [{ label: `探针 ${probe.probeId}`, map: probe.motionX }, { label: `探针 ${probe.probeId}`, map: probe.motionY }])
    for (const { label, map } of axisMaps) {
      if (!map.controllerId) continue
      const mc = motionStore.statuses.find(s => s.id === map.controllerId)
      if (!mc || mc.status !== 'Connected') {
        lastError.value = `${label}的位移机构 ${map.controllerId} 未连接`
        return
      }
    }

    lastError.value = ''
    resetRuntimeState()
    completeProbeDataPoints.value = null

    isStarting.value = true
    try {
      // 与五孔一致：启动前自动连接设备并启动采集，避免后端 StartAcquisition 因未连接而失败
      await ensureDevicesAcquiring()
      if (lastError.value) {
        resetRuntimeState()
        return
      }
      await PitotService.StartPitotTraversal(config.value as any)
      await fetchStatus()
    } catch (e) {
      console.error('startTest failed:', e)
      lastError.value = `启动测试失败: ${e}`
      resetRuntimeState()
    } finally {
      isStarting.value = false
    }
  }

  async function pauseTest() {
    try {
      await PitotService.PausePitotTraversal()
      await fetchStatus()
    } catch (e) {
      console.error('pauseTest failed:', e)
    }
  }

  async function resumeTest() {
    try {
      await PitotService.ResumePitotTraversal()
      await fetchStatus()
    } catch (e) {
      console.error('resumeTest failed:', e)
    }
  }

  async function stopTest() {
    try {
      await PitotService.StopPitotTraversal()
      let retries = 0
      const maxRetries = 10
      while (retries < maxRetries) {
        await fetchStatus()
        const status = taskStatus.value?.status
        if (status === 'idle' || status === 'completed' || status === 'error') {
          realtime.value = null
          break
        }
        await new Promise(resolve => setTimeout(resolve, 200))
        retries++
      }
      if (retries >= maxRetries) {
        console.warn('stopTest: 超时未收到停止确认，强制清理状态')
        realtime.value = null
      }
    } catch (e) {
      console.error('stopTest failed:', e)
      realtime.value = null
    }
  }

  // ==================== 实时数据监控 ====================

  async function startRealtimeMonitor() {
    try {
      await PitotService.StartPitotRealtimeMonitor(config.value as any)
    } catch (e) {
      console.error('startRealtimeMonitor failed:', e)
    }
  }

  async function stopRealtimeMonitor() {
    try {
      await PitotService.StopPitotRealtimeMonitor()
    } catch (e) {
      console.error('stopRealtimeMonitor failed:', e)
    }
  }

  async function selectAndStartRealtimeRecording() {
    try {
      return await PitotService.SelectAndStartPitotRealtimeRecording()
    } catch (e) {
      console.error('selectAndStartRealtimeRecording failed:', e)
      lastError.value = `开始实时录制失败: ${e}`
      return ''
    }
  }

  async function stopRealtimeRecording() {
    try {
      await PitotService.StopPitotRealtimeRecording()
    } catch (e) {
      console.error('stopRealtimeRecording failed:', e)
    }
  }

  async function fetchStatus() {
    try {
      taskStatus.value = await PitotService.GetPitotTraversalStatus() as PitotTraversalTaskStatus
    } catch (e) {
      console.warn('fetchStatus failed:', e)
    }
  }

  // ==================== 事件监听 ====================

  const eventListener = createWailsEventListener('pitot', [
    { channel: 'pitot:progress', handler: (event: any) => {
      progress.value = event.data as PitotTraversalProgressEvent
      progressReceivedAt.value = Date.now()
      tickNow.value = progressReceivedAt.value
    } },
    { channel: 'pitot:realtime', handler: (event: any) => { realtime.value = event.data as PitotTraversalRealtimeEvent } },
    {
      channel: 'pitot:complete',
      handler: async (event: any) => {
        const data = event.data as PitotTraversalCompleteEvent
        setCompleteData(data.probeDataPoints)
        await fetchStatus()
      },
    },
    {
      channel: 'pitot:error',
      handler: (event: any) => {
        const data = event.data as PitotTraversalErrorEvent
        lastError.value = data.error
        fetchStatus()
      },
    },
  ])

  const startListening = eventListener.start
  const stopListening = eventListener.stop

  function clearError() {
    lastError.value = ''
  }

  // ==================== CSV 导出（按探针独立导出） ====================

  function exportProbeCSV(probeId: string) {
    const probeData = completeProbeDataPoints.value?.[probeId] ?? []
    if (probeData.length === 0) return

    const isFan = config.value.layout.pattern === TraversalPattern.FAN
    const [primaryCol, secondaryCol] = isFan ? ['R(mm)', 'θ(°)'] : ['X', 'Y']
    const [primaryDir, secondaryDir] = isFan ? ['R', 'θ'] : ['X', 'Y']
    const headers = [
      '点号', '时间戳', '探针ID', primaryCol, secondaryCol,
      `${primaryDir}方向位移机构名`, `${primaryDir}方向轴号`, `${secondaryDir}方向位移机构名`, `${secondaryDir}方向轴号`,
      'Pt(表压)', 'Ps(表压)', 'P∞', 'T∞',
      '总压Pt(绝)', '静压Ps(绝)', '冲击压Pt-Ps', '动压q', '密度ρ', '静温Ts', '声速c', '马赫数Ma', '流速V', '计算模式',
      '采样数',
    ]
    const deviceStore = useDeviceStore()
    const prec = pitotProbePrecision(
      deviceStore.profiles,
      config.value.probes.find(p => p.probeId === probeId),
    )
    const rows = probeData.map(p => {
      const r = p.interpResult
      const method = r.valid ? (r.compressible ? '可压缩' : '不可压缩') : '无效'
      return [
        p.pointId, formatTimestamp(p.timestamp), p.probeId,
        p.x.toFixed(WRITE_PRECISION.position), p.y.toFixed(WRITE_PRECISION.position),
        p.xControllerName, p.xAxis, p.yControllerName, p.yAxis,
        p.rawData.pt.toFixed(prec.pt), p.rawData.ps.toFixed(prec.ps),
        p.rawData.pAtm.toFixed(prec.pAtm), p.rawData.tAtm.toFixed(prec.tAtm),
        r.ptAbs.toFixed(WRITE_PRECISION.pt), r.psAbs.toFixed(WRITE_PRECISION.ps),
        r.impactPressure.toFixed(WRITE_PRECISION.pitotQ),
        r.dynamicPressure.toFixed(WRITE_PRECISION.pitotQ), r.density.toFixed(WRITE_PRECISION.pitotDensity),
        r.satProbe.toFixed(WRITE_PRECISION.pitotTemp), r.soundSpeed.toFixed(WRITE_PRECISION.pitotSound),
        r.machProbe.toFixed(WRITE_PRECISION.mach), r.velocityProbe.toFixed(WRITE_PRECISION.velocity),
        method,
        p.sampleCount.toString(),
      ]
    })

    downloadCSV(`pitot-${probeId}`, headers, rows)
  }

  function setCompleteData(data: Record<string, PitotTraversalDataPoint[]>) {
    completeProbeDataPoints.value = data
  }

  // ==================== 配置持久化 ====================

  function saveConfig() {
    try {
      localStorage.setItem(configStorageKey, JSON.stringify(config.value))
      PitotService.SavePitotConfig(config.value as any).catch((e: unknown) => {
        console.error('保存皮托管测试配置到后端失败:', e)
      })
    } catch (e) {
      console.error('保存皮托管测试配置失败:', e)
    }
  }

  async function loadConfig() {
    try {
      try {
        const loaded = await PitotService.LoadPitotConfig() as any
        if (loaded && loaded.probes && loaded.probes.length > 0) {
          config.value = loaded as PitotTraversalConfig
          migrateLegacyConfig()
          localStorage.setItem(configStorageKey, JSON.stringify(config.value))
        } else {
          loadConfigFromLocal()
        }
      } catch {
        loadConfigFromLocal()
      }
    } catch (e) {
      console.error('加载皮托管测试配置失败:', e)
    }
    void refreshTimingPreview()
  }

  function loadConfigFromLocal() {
    try {
      const raw = localStorage.getItem(configStorageKey)
      if (!raw) return
      const data = JSON.parse(raw)
      if (data && data.probes && data.probes.length > 0) {
        config.value = data as PitotTraversalConfig
        migrateLegacyConfig()
      }
    } catch (e) {
      console.error('从localStorage加载皮托管配置失败:', e)
    }
  }

  // 补齐旧配置缺失字段，避免控件因字段不存在而报错
  function migrateLegacyConfig() {
    const cfg = config.value as any
    if (!cfg.probes) return
    if (cfg.sharedMotion === undefined) cfg.sharedMotion = false
    if (!cfg.sharedMotionX) cfg.sharedMotionX = { controllerId: '', axis: AxisName.X }
    if (!cfg.sharedMotionY) cfg.sharedMotionY = { controllerId: '', axis: AxisName.Y }
    if (cfg.dataMode !== PITOT_DATA_MODE.RAW) cfg.dataMode = PITOT_DATA_MODE.AVERAGE
    for (const probe of cfg.probes) {
      if (!probe.pAtmSource) probe.pAtmSource = defaultAtmSource(16)
      if (!probe.tAtmSource) probe.tAtmSource = defaultAtmSource(17)
    }
    ensureLayoutObjects()
  }

  function ensureLayoutObjects() {
    const layout = config.value.layout as any
    if (!layout) return
    if (layout.pattern === TraversalPattern.LINE && !layout.line) {
      layout.line = { axis: AxisName.X, start: -20, end: 20, step: 5, fixed: 0 }
    }
    if (layout.pattern === TraversalPattern.RECTANGLE && !layout.rectangle) {
      layout.rectangle = {
        xMin: -20, xMax: 20, yMin: -20, yMax: 20,
        xSteps: [{ start: -20, end: 20, step: 5 }],
        ySteps: [{ start: -20, end: 20, step: 5 }],
        xAxis: AxisName.X,
        yAxis: AxisName.Y,
      }
    }
    if (layout.pattern === TraversalPattern.FAN && !layout.fan) {
      layout.fan = {
        rSteps: [{ start: 0, end: 20, step: 5 }],
        thetaSteps: [{ start: 0, end: 90, step: 15 }],
        rAxis: AxisName.X,
        thetaAxis: AxisName.U,
      }
    }
  }

  watch(
    () => config.value.layout?.pattern,
    () => ensureLayoutObjects(),
    { immediate: true },
  )

  return {
    taskStatus, progress, realtime, isRunning, isStarting, isPaused, lastError,
    config, statusText, enabledProbes, maxProbes,
    completeProbeDataPoints,
    timing, timingPreview, liveElapsedMs, refreshTimingPreview,
    addProbe, removeProbe, ensureDevicesAcquiring,
    startTest, pauseTest, resumeTest, stopTest,
    fetchStatus, startListening, stopListening, clearError,
    exportProbeCSV, setCompleteData,
    saveConfig, loadConfig,
    startRealtimeMonitor, stopRealtimeMonitor,
    selectAndStartRealtimeRecording, stopRealtimeRecording,
  }
})
