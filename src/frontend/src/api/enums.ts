// ==================== 三孔插值移位测试枚举定义 ====================

// 设备类型
export const DeviceType = {
  SIMULATED: 'SIMULATED',
  EA2508A: 'EA2508A',
  EA2516A: 'EA2516A',
  EA2516T: 'EA2516T',
} as const

export type DeviceTypeValue = typeof DeviceType[keyof typeof DeviceType]

// 设备类型中文标签
export const DeviceTypeLabels: Record<DeviceTypeValue, string> = {
  [DeviceType.SIMULATED]: '模拟设备',
  [DeviceType.EA2508A]: 'EA2508A',
  [DeviceType.EA2516A]: 'EA2516A',
  [DeviceType.EA2516T]: 'EA2516T',
}

export interface DeviceTypeInfo {
  type: DeviceTypeValue
  label: string
  pressureChCount: number
  totalChCount: number
  isTemperature: boolean
  isRealDAQ: boolean
  supportsAtm: boolean // 是否支持大气压/温度采集使能（c 05 位图 0x0800）
  defaultHost: string
  defaultPort: number
  defaultUnit: string
}

export const deviceTypeRegistry: Record<DeviceTypeValue, DeviceTypeInfo> = {
  [DeviceType.EA2508A]: {
    type: 'EA2508A', label: 'EA2508A',
    pressureChCount: 8, totalChCount: 10, isTemperature: false, isRealDAQ: true, supportsAtm: true,
    defaultHost: '192.168.3.101', defaultPort: 9000, defaultUnit: 'kPa',
  },
  [DeviceType.EA2516A]: {
    type: 'EA2516A', label: 'EA2516A',
    pressureChCount: 16, totalChCount: 18, isTemperature: false, isRealDAQ: true, supportsAtm: true,
    defaultHost: '192.168.3.101', defaultPort: 9000, defaultUnit: 'kPa',
  },
  [DeviceType.EA2516T]: {
    type: 'EA2516T', label: 'EA2516T',
    pressureChCount: 16, totalChCount: 16, isTemperature: true, isRealDAQ: true, supportsAtm: false,
    defaultHost: '192.168.1.7', defaultPort: 9000, defaultUnit: '°C',
  },
  [DeviceType.SIMULATED]: {
    type: 'SIMULATED', label: '模拟设备',
    pressureChCount: 16, totalChCount: 18, isTemperature: false, isRealDAQ: false, supportsAtm: false,
    defaultHost: '127.0.0.1', defaultPort: 9000, defaultUnit: 'kPa',
  },
}

export function getDeviceInfo(type: DeviceTypeValue): DeviceTypeInfo {
  return deviceTypeRegistry[type] || deviceTypeRegistry[DeviceType.EA2516A]
}

// 是否支持 AD 平均次数配置（仅真实压力扫描阀 EA2508A/EA2516A，排除温度设备与模拟设备）
export function supportsADAveraging(type: string): boolean {
  const info = getDeviceInfo(type as DeviceTypeValue)
  return info.isRealDAQ && !info.isTemperature
}

// AD 平均关闭（不平均）时固定的最低次数
export const AD_AVERAGING_OFF_COUNT = 4

// AD 平均开启时可选次数（与后端 types.ADAveragingAllowedCounts 对齐）
export const adAveragingCountOptions: number[] = [8, 16, 32]

// 设备类型对应的总通道数（压力 + 大气压 + 大气温度）
export function getTotalChannelCount(type: DeviceTypeValue): number {
  return getDeviceInfo(type).totalChCount
}

// 三孔通道角色
export const ThreeHoleChannelRole = {
  P1: 'threeHole.p1',
  P2: 'threeHole.p2',
  P3: 'threeHole.p3',
  P_ATM: 'threeHole.pAtm',
  T_ATM: 'threeHole.tAtm',
} as const

export type ThreeHoleChannelRoleValue = typeof ThreeHoleChannelRole[keyof typeof ThreeHoleChannelRole]

// 通道角色中文标签
export const ThreeHoleChannelRoleLabels: Record<ThreeHoleChannelRoleValue, string> = {
  [ThreeHoleChannelRole.P1]: '1号孔压力',
  [ThreeHoleChannelRole.P2]: '2号孔压力(中心)',
  [ThreeHoleChannelRole.P3]: '3号孔压力',
  [ThreeHoleChannelRole.P_ATM]: '大气压',
  [ThreeHoleChannelRole.T_ATM]: '大气温度',
}

// 五孔通道角色（与后端 FiveHoleChannelRole 枚举对齐）
export const FiveHoleChannelRole = {
  P1: 'fiveHole.p1',
  P2: 'fiveHole.p2',
  P3: 'fiveHole.p3',
  P4: 'fiveHole.p4',
  P5: 'fiveHole.p5',
  P_ATM: 'fiveHole.pAtm',
  T_ATM: 'fiveHole.tAtm',
} as const

export type FiveHoleChannelRoleValue = typeof FiveHoleChannelRole[keyof typeof FiveHoleChannelRole]

// 五孔通道角色中文标签
export const FiveHoleChannelRoleLabels: Record<FiveHoleChannelRoleValue, string> = {
  [FiveHoleChannelRole.P1]: '1号孔压力',
  [FiveHoleChannelRole.P2]: '2号孔压力(中心)',
  [FiveHoleChannelRole.P3]: '3号孔压力',
  [FiveHoleChannelRole.P4]: '4号孔压力',
  [FiveHoleChannelRole.P5]: '5号孔压力',
  [FiveHoleChannelRole.P_ATM]: '大气压',
  [FiveHoleChannelRole.T_ATM]: '气流温度',
}

// 皮托管通道角色（与后端 PitotChannelRole 枚举对齐）
export const PitotChannelRole = {
  PT: 'pitot.pt',
  PS: 'pitot.ps',
} as const

export type PitotChannelRoleValue = typeof PitotChannelRole[keyof typeof PitotChannelRole]

// 皮托管通道角色中文标签
export const PitotChannelRoleLabels: Record<PitotChannelRoleValue, string> = {
  [PitotChannelRole.PT]: '总压 Pt（全压孔）',
  [PitotChannelRole.PS]: '静压 Ps（静压孔）',
}

// 布点模式
export const TraversalPattern = {
  LINE: 'line',
  RECTANGLE: 'rectangle',
  CUSTOM: 'custom',
  FAN: 'fan',
} as const

export type TraversalPatternValue = typeof TraversalPattern[keyof typeof TraversalPattern]

// 布点模式中文标签
export const TraversalPatternLabels: Record<TraversalPatternValue, string> = {
  [TraversalPattern.LINE]: '直线',
  [TraversalPattern.RECTANGLE]: '矩形',
  [TraversalPattern.CUSTOM]: '自定义',
  [TraversalPattern.FAN]: '扇形',
}

// 运动轴名
export const AxisName = {
  X: 'X',
  Y: 'Y',
  Z: 'Z',
  U: 'U',
} as const

export type AxisNameValue = typeof AxisName[keyof typeof AxisName]

// 热电偶类型（@f3 命令每个通道用单字符编码，仅支持以下单字符类型）
export const ThermocoupleType = {
  K: 'K',
  J: 'J',
  T: 'T',
  E: 'E',
  N: 'N',
  S: 'S',
  R: 'R',
  B: 'B',
  C: 'C',
} as const

export type ThermocoupleTypeValue = typeof ThermocoupleType[keyof typeof ThermocoupleType]

// 热电偶类型中文标签
export const ThermocoupleTypeLabels: Record<string, string> = {
  [ThermocoupleType.K]: 'K 型',
  [ThermocoupleType.J]: 'J 型',
  [ThermocoupleType.T]: 'T 型',
  [ThermocoupleType.E]: 'E 型',
  [ThermocoupleType.N]: 'N 型',
  [ThermocoupleType.S]: 'S 型',
  [ThermocoupleType.R]: 'R 型',
  [ThermocoupleType.B]: 'B 型',
  [ThermocoupleType.C]: 'C 型',
}

// 热电偶类型选项（用于 el-select）
export const thermocoupleTypeOptions: { value: string; label: string }[] =
  Object.entries(ThermocoupleTypeLabels).map(([value, label]) => ({
    value,
    label,
  }))

// EA2508A 温度通道传感器来源（@16 命令：internal=12 / thermocouple=13 / pt100=14）
export const TempSource = {
  INTERNAL: 'internal',
  THERMOCOUPLE: 'thermocouple',
  PT100: 'pt100',
} as const

export type TempSourceValue = typeof TempSource[keyof typeof TempSource]

// 温度源中文标签
export const TempSourceLabels: Record<TempSourceValue, string> = {
  [TempSource.INTERNAL]: '内部温度传感器',
  [TempSource.THERMOCOUPLE]: '外界热电偶传感器',
  [TempSource.PT100]: '外接PT100传感器',
}

// 温度源选项（用于 el-select）
export const tempSourceOptions: { value: string; label: string }[] =
  Object.entries(TempSourceLabels).map(([value, label]) => ({ value, label }))

// EA2508A 温度通道 @17 命令支持的热电偶类型（单字符 T/K/J/E/S）
export const ea2508aTempThermocoupleOptions: { value: string; label: string }[] =
  ['T', 'K', 'J', 'E', 'S'].map(t => ({ value: t, label: `${t} 型` }))

// 各热电偶类型的量程范围（°C），用于根据热电偶类型同步温度量程
export const ThermocoupleRanges: Record<string, { min: number; max: number }> = {
  [ThermocoupleType.K]: { min: -200, max: 1260 },
  [ThermocoupleType.J]: { min: -210, max: 760 },
  [ThermocoupleType.T]: { min: -200, max: 350 },
  [ThermocoupleType.E]: { min: -200, max: 900 },
  [ThermocoupleType.N]: { min: -270, max: 1300 },
  [ThermocoupleType.S]: { min: 0, max: 1450 },
  [ThermocoupleType.R]: { min: 0, max: 1480 },
  [ThermocoupleType.B]: { min: 0, max: 1700 },
  [ThermocoupleType.C]: { min: 0, max: 2315 },
}

// 获取热电偶类型的量程，未知类型回退到 K 型
export function getThermocoupleRange(tcType: string): { min: number; max: number } {
  return ThermocoupleRanges[tcType] || ThermocoupleRanges[ThermocoupleType.K]
}
