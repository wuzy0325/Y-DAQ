package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/exp/slog"

	"yx-daq/internal/app"
	"yx-daq/internal/logger"
	"yx-daq/internal/types"
	"yx-daq/win7/server"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

const backendAddr = "127.0.0.1:18181"

func main() {
	if err := logger.Init(types.DefaultLoggingConfig()); err != nil {
		println("logger init failed:", err.Error())
	}

	core := app.NewCore()
	hub := winserver.NewHub()
	dialogs := winserver.NewDialogBridge(hub)

	wailsApp := application.New(application.Options{})
	application.SetEventSink(hub.Emit)
	application.SetDialogHandler(dialogs.Open)
	application.SetWindowOpenHandler(winserver.WindowOpenHandler(hub))
	core.Startup(wailsApp)

	services := map[string]any{
		"DeviceService":      &app.DeviceService{Core: core},
		"MotionService":      &app.MotionService{Core: core},
		"ThreeHoleService":   &app.ThreeHoleService{Core: core},
		"FiveHoleService":    &app.FiveHoleService{Core: core},
		"PitotService":       &app.PitotService{Core: core},
		"CalibrationService": &app.CalibrationService{Core: core},
		"DataService":        &app.DataService{Core: core},
		"ConfigService":      &app.ConfigService{Core: core},
		"LogService":         &app.LogService{Core: core},
	}

	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		slog.Error("读取内嵌前端资源失败", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.Handle("/api/rpc", winserver.NewRPCHandler(services))
	mux.Handle("/api/events", hub)
	mux.Handle("/api/dialog/response", dialogs)
	mux.Handle("/", winserver.NewStaticHandler(dist))

	server := &http.Server{
		Addr:              backendAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("YX-DAQ Win7 后端启动", "addr", backendAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("后端 HTTP 服务启动失败", "err", err)
			os.Exit(1)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	sig := <-sigCh
	slog.Info("收到退出信号，正在关闭", "signal", fmt.Sprint(sig))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = server.Shutdown(ctx)
	cancel()
	core.Shutdown()
}
