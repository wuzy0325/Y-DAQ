package pitot

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/types"
)

// PitotCsvWriter 皮托管移位测试 CSV 写入器（每探针独立一个文件）
type PitotCsvWriter struct {
	file     *os.File
	writer   *csv.Writer
	flushCnt int
	// prec 该探针原始采集列的落盘小数位（与界面显示一致，见 ResolveProbePrecision）
	prec ProbePrecision
}

const pitotCsvFlushInterval = 50

// NewPitotCsvWriter 创建 CSV 写入器
func NewPitotCsvWriter() *PitotCsvWriter {
	return &PitotCsvWriter{}
}

// Initialize 初始化 CSV 文件（创建文件、写表头）
// savePath: 保存目录；baseName: 基础文件名（不含扩展名）；probeID: 探针ID（用于文件名区分）
// pattern: 布点模式；扇面模式下点位列为 R(mm)/θ(°)，方向列标注 R/θ，其余模式为 X/Y
// prec: 该探针原始采集列的落盘小数位（界面显示精度）
func (w *PitotCsvWriter) Initialize(savePath string, baseName string, probeID string, pattern types.TraversalPattern, prec ProbePrecision) error {
	if baseName == "" {
		baseName = fmt.Sprintf("PitotTraversal-%s", time.Now().Format("2006-01-02"))
	}
	fileName := fmt.Sprintf("%s_%s.csv", baseName, probeID)

	if err := os.MkdirAll(savePath, 0755); err != nil {
		return fmt.Errorf("创建保存目录失败: %w", err)
	}
	filePath := filepath.Join(savePath, fileName)

	file, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("创建CSV文件失败: %w", err)
	}

	// 写入 UTF-8 BOM
	if _, err := file.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		slog.Error("写入CSV文件BOM失败", "err", err)
	}

	w.file = file
	w.writer = csv.NewWriter(file)
	w.prec = prec

	primaryCol, secondaryCol := "X", "Y"
	primaryDir, secondaryDir := "X", "Y"
	if pattern == types.TraversalPatternFan {
		primaryCol, secondaryCol = "R(mm)", "θ(°)"
		primaryDir, secondaryDir = "R", "θ"
	}

	header := []string{
		"点号", "时间戳", "探针ID", primaryCol, secondaryCol,
		primaryDir + "方向位移机构名", primaryDir + "方向轴号", secondaryDir + "方向位移机构名", secondaryDir + "方向轴号",
		"Pt(表压)", "Ps(表压)", "P∞", "T∞",
		"总压Pt(绝)", "静压Ps(绝)", "冲击压Pt-Ps", "动压q", "密度ρ", "静温Ts", "声速c", "马赫数Ma", "流速V", "计算模式",
		"采样数",
	}
	if err := w.writer.Write(header); err != nil {
		return fmt.Errorf("写入CSV表头失败: %w", err)
	}
	w.writer.Flush()

	return nil
}

// AppendPoint 追加一个数据点
func (w *PitotCsvWriter) AppendPoint(dp types.PitotTraversalDataPoint) error {
	if w.writer == nil {
		return fmt.Errorf("CSV写入器未初始化")
	}

	method := "无效"
	if dp.InterpResult.Valid {
		method = FormatPitotMethod(dp.InterpResult.Compressible)
	}

	record := []string{
		dp.PointID,
		formatTimestamp(dp.Timestamp),
		dp.ProbeID,
		formatPrec(dp.X, types.WritePrecPosition),
		formatPrec(dp.Y, types.WritePrecPosition),
		dp.XControllerName,
		string(dp.XAxis),
		dp.YControllerName,
		string(dp.YAxis),
		formatPrec(dp.RawData.Pt, w.prec.Pt),
		formatPrec(dp.RawData.Ps, w.prec.Ps),
		formatPrec(dp.RawData.PAtm, w.prec.PAtm),
		formatPrec(dp.RawData.TAtm, w.prec.TAtm),
		formatPrec(dp.InterpResult.PtAbs, types.WritePrecPt),
		formatPrec(dp.InterpResult.PsAbs, types.WritePrecPs),
		formatPrec(dp.InterpResult.ImpactPressure, types.WritePrecPitotQ),
		formatPrec(dp.InterpResult.DynamicPressure, types.WritePrecPitotQ),
		formatPrec(dp.InterpResult.Density, types.WritePrecPitotDensity),
		formatPrec(dp.InterpResult.SATProbe, types.WritePrecPitotTemp),
		formatPrec(dp.InterpResult.SoundSpeed, types.WritePrecPitotSound),
		formatPrec(dp.InterpResult.MachProbe, types.WritePrecMach),
		formatPrec(dp.InterpResult.VelocityProbe, types.WritePrecVelocity),
		method,
		fmt.Sprintf("%d", dp.SampleCount),
	}

	if err := w.writer.Write(record); err != nil {
		return fmt.Errorf("写入CSV记录失败: %w", err)
	}

	w.flushCnt++
	if w.flushCnt%pitotCsvFlushInterval == 0 {
		w.writer.Flush()
	}

	return nil
}

// Close 关闭文件
func (w *PitotCsvWriter) Close() {
	if w.writer != nil {
		w.writer.Flush()
	}
	if w.file != nil {
		w.file.Close() // 关闭时连接/文件可能已不可用，忽略错误
		w.file = nil
	}
}

// formatTimestamp 将 UnixMilli 时间戳格式化为可读时间（本地时区，毫秒精度）
// 时间戳缺失（<=0）时输出空字符串
func formatTimestamp(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05.000")
}
