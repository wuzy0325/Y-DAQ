import type { PitotChannelRoleValue, TraversalPatternValue, AxisNameValue } from '../../api/enums'

// ==================== 原始数据 & 解析结果 ====================

export interface PitotRawData {
  pt: number; ps: number
  pAtm: number; tAtm: number
}

export interface PitotInterpolationResult {
  ptProbe: number; psProbe: number
  ptAbs: number; psAbs: number
  impactPressure: number; dynamicPressure: number
  density: number
  satProbe: number; soundSpeed: number
  machProbe: number; velocityProbe: number
  compressible: boolean
  valid: boolean; errorMsg?: string
}

// ==================== 数据点 & 状态 ====================

export interface PitotTraversalDataPoint {
  pointId: string; probeId: string; x: number; y: number
  xControllerName: string; xAxis: AxisNameValue
  yControllerName: string; yAxis: AxisNameValue
  rawData: PitotRawData; interpResult: PitotInterpolationResult
  sampleCount: number; timestamp: number
}

export interface PitotProbeStatus {
  probeId: string
  phase: string // moving/waiting/acquiring/completed
  currentX: number; currentY: number
  rawData?: PitotRawData | null
  interpResult?: PitotInterpolationResult | null
}

export interface PitotProbeRealtimeItem {
  probeId: string
  rawData: PitotRawData
  interpResult: PitotInterpolationResult
}

// ==================== 耗时预估 vs 实际 ====================

export interface PitotTraversalTiming {
  estimatedTotalMs: number
  estMoveTotalMs: number
  estDwellTotalMs: number
  estSampleTotalMs: number
  estMoveMsPerPoint: number
  estDwellMsPerPoint: number
  estSampleMsPerPoint: number
  sampleHz: number
  actualElapsedMs: number
  actualMoveMs: number
  actualDwellMs: number
  actualSampleMs: number
  actualPoints: number
}

export interface PitotTraversalTaskStatus {
  taskId: string; status: string
  totalPoints: number; completedPoints: number; progress: number
  currentPoint?: { id: string; x: number; y: number } | null
  probeStatuses: PitotProbeStatus[]
  lastError?: string
  timing?: PitotTraversalTiming | null
}

// ==================== 事件类型 ====================

export interface PitotTraversalProgressEvent {
  taskId: string; totalPoints: number; completedPoints: number
  progress: number; currentX: number; currentY: number
  phase?: string
  probeStatuses: PitotProbeStatus[]
  timing?: PitotTraversalTiming | null
}

export interface PitotTraversalRealtimeEvent {
  taskId: string; pointId: string; phase?: string
  probeRealtime: PitotProbeRealtimeItem[]
}

export interface PitotTraversalCompleteEvent {
  taskId: string; status: string
  probeDataPoints: Record<string, PitotTraversalDataPoint[]>
}

export interface PitotTraversalErrorEvent {
  taskId: string; error: string; isFatal: boolean
}

// ==================== 布点配置（复用三孔/五孔 TraversalLayout） ====================

export interface StepSegment {
  start: number; end: number; step: number
}

export interface LineLayout {
  axis: AxisNameValue
  start: number
  end: number
  step: number
  fixed: number
}

export interface RectangleLayout {
  xMin: number; xMax: number; yMin: number; yMax: number
  xSteps: StepSegment[]; ySteps: StepSegment[]
  xAxis: AxisNameValue
  yAxis: AxisNameValue
}

export interface FanLayout {
  rSteps: StepSegment[]
  thetaSteps: StepSegment[]
  rAxis: AxisNameValue
  thetaAxis: AxisNameValue
}

export interface TraversalLayout {
  pattern: TraversalPatternValue
  line?: LineLayout
  rectangle?: RectangleLayout
  fan?: FanLayout
  customPoints?: { id: string; x: number; y: number }[]
}

// ==================== 探针/通道/运动轴配置 ====================

export interface PitotProbeChannelConfig {
  name: string
  role: PitotChannelRoleValue
  deviceId: string
  channel: number
  enabled: boolean
}

export interface PitotMotionAxisMapping {
  controllerId: string
  axis: AxisNameValue
}

// 大气压/气流温度数据源模式
export const ATM_SOURCE_MODE = {
  DEVICE: 'device',
  MANUAL: 'manual',
} as const

export type PitotAtmSourceMode = typeof ATM_SOURCE_MODE[keyof typeof ATM_SOURCE_MODE]

export interface PitotAtmSource {
  mode: PitotAtmSourceMode
  deviceId: string
  channel: number
  manualValue: number
}

export interface PitotProbeConfig {
  probeId: string // probe1..probeN (N≤8)
  enabled: boolean
  probeChannels: PitotProbeChannelConfig[]
  motionX: PitotMotionAxisMapping
  motionY: PitotMotionAxisMapping
  pAtmSource: PitotAtmSource
  tAtmSource: PitotAtmSource
}

// ==================== 数据保存模式 ====================

export const PITOT_DATA_MODE = {
  AVERAGE: 'average', // 默认：3σ 滤波平均后每点位保存一个数据点
  RAW: 'raw',         // 保存每个原始采样帧及其解析结果
} as const

export type PitotDataMode = typeof PITOT_DATA_MODE[keyof typeof PITOT_DATA_MODE]

// ==================== 全局配置 ====================

export interface PitotTraversalConfig {
  name: string
  layout: TraversalLayout
  dwellTimeMs: number
  samplesPerPoint: number
  motionTimeoutMs: number
  dataMode: PitotDataMode
  sharedMotion: boolean
  sharedMotionX: PitotMotionAxisMapping
  sharedMotionY: PitotMotionAxisMapping
  probes: PitotProbeConfig[]
  savePath: string
  saveFileName: string
}
