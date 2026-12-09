package five_hole

import (
	"encoding/csv"
	"fmt"
	"golang.org/x/exp/slog"
	"os"
	"path/filepath"
	"time"

	"yx-daq/internal/types"
)

// FiveHoleCsvWriter 五孔移位测试 CSV 写入器（每探针独立一个文件）
type FiveHoleCsvWriter struct {
	file     *os.File
	writer   *csv.Writer
	flushCnt int
	// prec 该探针原始采集列的落盘小数位（与界面显示一致，见 ResolveProbePrecision）
	prec ProbePrecision
}

const fiveHoleCsvFlushInterval = 50

// NewFiveHoleCsvWriter 创建 CSV 写入器
func NewFiveHoleCsvWriter() *FiveHoleCsvWriter {
	return &FiveHoleCsvWriter{}
}

// Initialize 初始化 CSV 文件（创建文件、写表头）
// savePath: 保存目录；baseName: 基础文件名（不含扩展名）；probeID: 探针ID（用于文件名区分）
// pattern: 布点模式；扇面模式下点位列为 R(mm)/θ(°)，方向列标注 R/θ，其余模式为 X/Y
// prec: 该探针原始采集列的落盘小数位（界面显示精度）
func (w *FiveHoleCsvWriter) Initialize(savePath string, baseName string, probeID string, pattern types.TraversalPattern, prec ProbePrecision) error {
	if baseName == "" {
		baseName = fmt.Sprintf("FiveHoleTraversal-%s", time.Now().Format("2006-01-02"))
	}
	// 文件名含 probeID 以区分各探针
	fileName := fmt.Sprintf("%s_%s.csv", baseName, probeID)

	if err := os.MkdirAll(savePath, 0755); err != nil {
		return fmt.Errorf("create save directory failed: %w", err)
	}
	filePath := filepath.Join(savePath, fileName)

	file, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("create csv file failed: %w", err)
	}

	// 写入 UTF-8 BOM
	if _, err := file.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		slog.Error("write BOM to csv file failed", "err", err)
	}

	w.file = file
	w.writer = csv.NewWriter(file)
	w.prec = prec

	// 点位/方向列标签：扇面为 R/θ（轴坐标），其余为 X/Y
	primaryCol, secondaryCol := "X", "Y"   // 点位值列（扇面带单位）
	primaryDir, secondaryDir := "X", "Y"   // 方向机构/轴号列
	if pattern == types.TraversalPatternFan {
		primaryCol, secondaryCol = "R(mm)", "θ(°)"
		primaryDir, secondaryDir = "R", "θ"
	}

	// 写入表头（时间戳紧随点号；含 β 列及仓库富字段：CAS/SAT/动压/密度/Vx/Vy/Vz；X/Y 方向位移机构名 与轴号）
	header := []string{
		"点号", "时间戳", "探针ID", primaryCol, secondaryCol,
		primaryDir + "方向位移机构名", primaryDir + "方向轴号", secondaryDir + "方向位移机构名", secondaryDir + "方向轴号",
		"P1", "P2", "P3", "P4", "P5", "P∞", "T∞",
		"总压Pt", "静压Ps", "马赫数Ma", "攻角Alpha", "侧滑角Beta", "速度V",
		"校正空速CAS", "静温SAT", "动压Qc", "密度ρ",
		"速度Vx", "速度Vy", "速度Vz",
		"采样数",
	}
	if err := w.writer.Write(header); err != nil {
		return fmt.Errorf("write header failed: %w", err)
	}
	w.writer.Flush()

	return nil
}

// AppendPoint 追加一个数据点
func (w *FiveHoleCsvWriter) AppendPoint(dp types.FiveHoleTraversalDataPoint) error {
	if w.writer == nil {
		return fmt.Errorf("csv writer not initialized")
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
		formatPrec(dp.RawData.P1, w.prec.P1),
		formatPrec(dp.RawData.P2, w.prec.P2),
		formatPrec(dp.RawData.P3, w.prec.P3),
		formatPrec(dp.RawData.P4, w.prec.P4),
		formatPrec(dp.RawData.P5, w.prec.P5),
		formatPrec(dp.RawData.PAtm, w.prec.PAtm),
		formatPrec(dp.RawData.TAtm, w.prec.TAtm),
		formatPrec(dp.InterpResult.PtProbe, types.WritePrecPt),
		formatPrec(dp.InterpResult.PsProbe, types.WritePrecPs),
		formatPrec(dp.InterpResult.MachProbe, types.WritePrecMach),
		formatPrec(dp.InterpResult.AlphaProbe, types.WritePrecAlpha),
		formatPrec(dp.InterpResult.BetaProbe, types.WritePrecBeta),
		formatPrec(dp.InterpResult.VelocityProbe, types.WritePrecVelocity),
		formatPrec(dp.InterpResult.CASProbe, types.WritePrecCAS),
		formatPrec(dp.InterpResult.SATProbe, types.WritePrecSAT),
		formatPrec(dp.InterpResult.DynamicPressure, types.WritePrecQc),
		formatPrec(dp.InterpResult.Density, types.WritePrecDensity),
		formatPrec(dp.InterpResult.VxProbe, types.WritePrecVxyz),
		formatPrec(dp.InterpResult.VyProbe, types.WritePrecVxyz),
		formatPrec(dp.InterpResult.VzProbe, types.WritePrecVxyz),
		fmt.Sprintf("%d", dp.SampleCount),
	}

	if err := w.writer.Write(record); err != nil {
		return fmt.Errorf("write record failed: %w", err)
	}

	w.flushCnt++
	if w.flushCnt%fiveHoleCsvFlushInterval == 0 {
		w.writer.Flush()
	}

	return nil
}

// Close 关闭文件
func (w *FiveHoleCsvWriter) Close() {
	if w.writer != nil {
		w.writer.Flush()
	}
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
}

// formatTimestamp 将 UnixMilli 时间戳格式化为可读时间（本地时区，毫秒精度）
// 与 realtime_recorder 的表头时间格式保持一致；时间戳缺失（<=0）时输出空字符串
func formatTimestamp(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05.000")
}
