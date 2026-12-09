package types

// ==================== 皮托管原始数据 ====================

// PitotRawData 皮托管原始数据
// 压力通道为表压（Pa，相对当地大气压），PAtm 为绝对大气压（Pa），TAtm 为气流静温（℃）
type PitotRawData struct {
	Pt   float64 `json:"pt"`   // 总压（表压 Pa）
	Ps   float64 `json:"ps"`   // 静压（表压 Pa）
	PAtm float64 `json:"pAtm"` // 大气压（绝对压力 Pa）
	TAtm float64 `json:"tAtm"` // 气流静温（℃）
}

// ==================== 皮托管解析结果 ====================

// PitotInterpolationResult 皮托管流速解析结果
// 压力字段约定：PtProbe/PsProbe 为表压，PtAbs/PsAbs 为叠加当地大气压后的绝对压力；
// SATProbe 为静温（K），SoundSpeed 为当地声速（m/s），Compressible 标记是否走可压缩公式。
type PitotInterpolationResult struct {
	PtProbe         float64 `json:"ptProbe"`         // 总压（表压 Pa）
	PsProbe         float64 `json:"psProbe"`         // 静压（表压 Pa）
	PtAbs           float64 `json:"ptAbs"`           // 绝对总压（Pa）
	PsAbs           float64 `json:"psAbs"`           // 绝对静压（Pa）
	ImpactPressure  float64 `json:"impactPressure"`  // 总静压差 Pt-Ps（Pa）；可压缩时不等同于 1/2ρV²
	DynamicPressure float64 `json:"dynamicPressure"` // 动压 q=1/2ρV²（Pa）
	Density         float64 `json:"density"`         // 密度（kg/m³）
	SATProbe        float64 `json:"satProbe"`        // 静温 Ts（K）
	SoundSpeed      float64 `json:"soundSpeed"`      // 当地声速 c（m/s）
	MachProbe       float64 `json:"machProbe"`       // 马赫数
	VelocityProbe   float64 `json:"velocityProbe"`   // 流速 V（m/s）
	Compressible    bool    `json:"compressible"`    // true=可压缩公式，false=低速不可压缩公式
	Valid           bool    `json:"valid"`           // 结果是否有效
	ErrorMsg        string  `json:"errorMsg,omitempty"`
}

// ==================== 皮托管测试数据点 ====================

// PitotTraversalDataPoint 皮托管移位测试数据点（每探针一份）
type PitotTraversalDataPoint struct {
	PointID         string                   `json:"pointId"`
	ProbeID         string                   `json:"probeId"`
	X               float64                  `json:"x"`
	Y               float64                  `json:"y"`
	XControllerName string                   `json:"xControllerName"` // X 方向位移机构名
	XAxis           AxisName                 `json:"xAxis"`           // X 方向轴号
	YControllerName string                   `json:"yControllerName"` // Y 方向位移机构名
	YAxis           AxisName                 `json:"yAxis"`           // Y 方向轴号
	RawData         PitotRawData             `json:"rawData"`
	InterpResult    PitotInterpolationResult `json:"interpResult"`
	SampleCount     int                      `json:"sampleCount"`
	Timestamp       int64                    `json:"timestamp"`
}

// PitotTraversalTiming 皮托管移位测试耗时统计（预估 vs 实际）
//
// 预估口径（理论值，启动前即可算出）：
//
//	移动 = 点位间距离 / 轴配置最大速度（同相位多轴并行取最大；扇面 θ 相与 R 相串行相加）
//	驻留 = 配置驻留时间
//	采样 = 采样次数 × 最慢采集设备出帧周期（采样频率 = 1000/PeriodMs）
//
// 实际口径：移动/驻留/采样三段分别实测（暂停时长不计入），
// 总耗时为测试开始至今扣除暂停时间。
type PitotTraversalTiming struct {
	// ===== 预估（全点位合计） =====
	EstimatedTotalMs int64 `json:"estimatedTotalMs"`
	EstMoveTotalMs   int64 `json:"estMoveTotalMs"`
	EstDwellTotalMs  int64 `json:"estDwellTotalMs"`
	EstSampleTotalMs int64 `json:"estSampleTotalMs"`
	// ===== 预估（单点位，界面展示"每点：移动+驻留+采样"） =====
	EstMoveMsPerPoint   int64   `json:"estMoveMsPerPoint"`
	EstDwellMsPerPoint  int64   `json:"estDwellMsPerPoint"`
	EstSampleMsPerPoint int64   `json:"estSampleMsPerPoint"`
	SampleHz            float64 `json:"sampleHz"`
	// ===== 实际（累计） =====
	ActualElapsedMs int64 `json:"actualElapsedMs"`
	ActualMoveMs    int64 `json:"actualMoveMs"`
	ActualDwellMs   int64 `json:"actualDwellMs"`
	ActualSampleMs  int64 `json:"actualSampleMs"`
	ActualPoints    int   `json:"actualPoints"`
}

// ==================== 皮托管测试状态 ====================

// PitotProbeStatus 单根皮托管实时状态
type PitotProbeStatus struct {
	ProbeID      string                    `json:"probeId"`
	Phase        string                    `json:"phase"` // moving/waiting/acquiring/completed
	CurrentX     float64                   `json:"currentX"`
	CurrentY     float64                   `json:"currentY"`
	RawData      *PitotRawData             `json:"rawData,omitempty"`
	InterpResult *PitotInterpolationResult `json:"interpResult,omitempty"`
}

// PitotTraversalTaskStatus 皮托管测试任务状态
type PitotTraversalTaskStatus struct {
	TaskID          string                `json:"taskId"`
	Status          TraversalTestStatus   `json:"status"`
	TotalPoints     int                   `json:"totalPoints"`
	CompletedPoints int                   `json:"completedPoints"`
	Progress        float64               `json:"progress"`
	CurrentPoint    *TraversalPoint       `json:"currentPoint,omitempty"`
	ProbeStatuses   []PitotProbeStatus    `json:"probeStatuses"`
	LastError       string                `json:"lastError,omitempty"`
	Timing          *PitotTraversalTiming `json:"timing,omitempty"`
}

// ==================== 皮托管事件类型 ====================

// PitotTraversalProgressEvent 进度事件
type PitotTraversalProgressEvent struct {
	TaskID          string                `json:"taskId"`
	TotalPoints     int                   `json:"totalPoints"`
	CompletedPoints int                   `json:"completedPoints"`
	Progress        float64               `json:"progress"`
	CurrentX        float64               `json:"currentX"`
	CurrentY        float64               `json:"currentY"`
	Phase           string                `json:"phase,omitempty"`
	ProbeStatuses   []PitotProbeStatus    `json:"probeStatuses"`
	Timing          *PitotTraversalTiming `json:"timing,omitempty"`
}

// PitotTraversalRealtimeEvent 实时数据事件（含所有启用探针的实时数据）
type PitotTraversalRealtimeEvent struct {
	TaskID        string                   `json:"taskId"`
	PointID       string                   `json:"pointId"`
	Phase         string                   `json:"phase,omitempty"`
	ProbeRealtime []PitotProbeRealtimeItem `json:"probeRealtime"`
}

// PitotProbeRealtimeItem 单根皮托管实时数据项
type PitotProbeRealtimeItem struct {
	ProbeID      string                   `json:"probeId"`
	RawData      PitotRawData             `json:"rawData"`
	InterpResult PitotInterpolationResult `json:"interpResult"`
}

// PitotTraversalCompleteEvent 完成事件
type PitotTraversalCompleteEvent struct {
	TaskID          string                               `json:"taskId"`
	Status          TraversalTestStatus                  `json:"status"`
	ProbeDataPoints map[string][]PitotTraversalDataPoint `json:"probeDataPoints"`
}

// PitotTraversalErrorEvent 错误事件
type PitotTraversalErrorEvent struct {
	TaskID  string `json:"taskId"`
	Error   string `json:"error"`
	IsFatal bool   `json:"isFatal"`
}
