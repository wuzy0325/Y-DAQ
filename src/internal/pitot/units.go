package pitot

import (
	"fmt"
	"strings"

	"yx-daq/internal/types"
)

// pressureToPa 把设备通道压力值换算为 Pa
// 单位为空时按 Pa 处理（兼容未配置单位的模拟设备/旧配置）
func pressureToPa(value float64, unit string) (float64, error) {
	unit = strings.TrimSpace(unit)
	if unit == "" {
		return value, nil
	}
	pa, err := types.ConvertPressureToPa(value, unit)
	if err != nil {
		return 0, fmt.Errorf("压力单位 %q 无法换算为 Pa: %w", unit, err)
	}
	return pa, nil
}

// temperatureToCelsius 把设备通道温度值换算为 ℃
// 支持 ℃/K/°F 三类常见单位；单位为空时按 ℃ 处理
func temperatureToCelsius(value float64, unit string) (float64, error) {
	switch strings.TrimSpace(unit) {
	case "", "°C", "℃", "C", "c":
		return value, nil
	case "K", "k":
		return value - 273.15, nil
	case "°F", "℉", "F", "f":
		return (value - 32) * 5 / 9, nil
	default:
		return 0, fmt.Errorf("温度单位 %q 无法换算为 ℃", unit)
	}
}
