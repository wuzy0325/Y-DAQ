package pitot

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/types"
)

// RealtimeRecorder 皮托管实时数据录制器
// 单个 CSV 文件，每次实时事件遍历 evt.ProbeRealtime 写入每探针一行
type RealtimeRecorder struct {
	mu        sync.Mutex
	recording atomic.Bool
	file      *os.File
	writer    *csv.Writer
	// precisions 各探针原始采集列的落盘小数位（key=ProbeID）；缺失的探针用默认精度
	precisions map[string]ProbePrecision
}

// NewRealtimeRecorder 创建实时数据录制器
func NewRealtimeRecorder() *RealtimeRecorder {
	return &RealtimeRecorder{}
}

// Start 开始录制到指定文件路径（含完整文件名）
// precisions: 各探针原始采集列的落盘小数位（key=ProbeID，由 ResolveProbesPrecision 解析）；
// 传 nil 或探针缺失时该探针用默认精度（types.FallbackChannelPrecision）
func (r *RealtimeRecorder) Start(filePath string, precisions map[string]ProbePrecision) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.recording.Load() {
		return fmt.Errorf("已在录制中")
	}

	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return fmt.Errorf("创建录制目录失败: %w", err)
	}

	file, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("创建录制文件失败: %w", err)
	}

	// UTF-8 BOM
	if _, err := file.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		file.Close() // 写入失败后立即关闭，忽略关闭错误
		return fmt.Errorf("写入录制文件BOM失败: %w", err)
	}

	r.file = file
	r.writer = csv.NewWriter(file)
	r.precisions = precisions
	r.recording.Store(true)

	header := []string{
		"Timestamp", "PointID", "Phase", "ProbeID",
		"Pt(表压)", "Ps(表压)", "P∞", "T∞",
		"总压Pt(绝)", "静压Ps(绝)", "冲击压Pt-Ps", "动压q", "密度ρ", "静温Ts", "声速c", "马赫数Ma", "流速V", "计算模式",
	}
	if err := r.writer.Write(header); err != nil {
		r.recording.Store(false)
		file.Close() // 写入表头失败，关闭文件，忽略关闭错误
		r.file = nil
		r.writer = nil
		return fmt.Errorf("写入录制表头失败: %w", err)
	}
	r.writer.Flush()
	return nil
}

// Record 写入一条实时数据记录（遍历 evt.ProbeRealtime，每探针写一行）
func (r *RealtimeRecorder) Record(evt types.PitotTraversalRealtimeEvent) {
	if !r.recording.Load() {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.recording.Load() || r.writer == nil {
		return
	}

	ts := time.Now().Format("2006-01-02 15:04:05.000")
	for _, item := range evt.ProbeRealtime {
		prec, ok := r.precisions[item.ProbeID]
		if !ok {
			prec = DefaultProbePrecision()
		}
		method := "无效"
		if item.InterpResult.Valid {
			method = FormatPitotMethod(item.InterpResult.Compressible)
		}
		record := []string{
			ts,
			evt.PointID,
			evt.Phase,
			item.ProbeID,
			formatPrec(item.RawData.Pt, prec.Pt),
			formatPrec(item.RawData.Ps, prec.Ps),
			formatPrec(item.RawData.PAtm, prec.PAtm),
			formatPrec(item.RawData.TAtm, prec.TAtm),
			formatPrec(item.InterpResult.PtAbs, types.WritePrecPt),
			formatPrec(item.InterpResult.PsAbs, types.WritePrecPs),
			formatPrec(item.InterpResult.ImpactPressure, types.WritePrecPitotQ),
			formatPrec(item.InterpResult.DynamicPressure, types.WritePrecPitotQ),
			formatPrec(item.InterpResult.Density, types.WritePrecPitotDensity),
			formatPrec(item.InterpResult.SATProbe, types.WritePrecPitotTemp),
			formatPrec(item.InterpResult.SoundSpeed, types.WritePrecPitotSound),
			formatPrec(item.InterpResult.MachProbe, types.WritePrecMach),
			formatPrec(item.InterpResult.VelocityProbe, types.WritePrecVelocity),
			method,
		}
		if err := r.writer.Write(record); err != nil {
			slog.Debug("realtime recorder write failed", "err", err)
		}
	}
	r.writer.Flush()
}

// Stop 停止录制并关闭文件
func (r *RealtimeRecorder) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.recording.Load() {
		return
	}
	r.recording.Store(false)
	r.precisions = nil
	if r.writer != nil {
		r.writer.Flush()
		r.writer = nil
	}
	if r.file != nil {
		r.file.Close() // 关闭时文件可能已不可用，忽略错误
		r.file = nil
	}
}

// IsRecording 是否正在录制
func (r *RealtimeRecorder) IsRecording() bool {
	return r.recording.Load()
}
