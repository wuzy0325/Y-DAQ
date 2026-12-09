package app

import (
	"context"

	"yx-daq/internal/wailscompat"
)

// CoreService 应用生命周期管理服务
type CoreService struct {
	Core *Core
}

// ServiceStartup 在服务注册时调用，初始化核心
func (s *CoreService) ServiceStartup(ctx context.Context, _ wailscompat.ServiceOptions) error {
	s.Core.Startup(wailscompat.Get())
	return nil
}

// ServiceShutdown 在应用关闭时调用
func (s *CoreService) ServiceShutdown() error {
	s.Core.Shutdown()
	return nil
}
