package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// 内嵌 NSIS 安装包；构建前由 scripts/build-setup-boot.ps1 复制到本目录。
//
//go:embed yx-daq-installer.exe
var installer []byte

func main() {
	if err := runInstaller(); err != nil {
		fail(err.Error())
	}
}

func runInstaller() error {
	// NSIS 启动阶段必须能写 %TEMP%。这里把 TEMP 指向一个确认可写的目录，
	// 再把内嵌安装包释放到该目录并启动，避免系统 TEMP 被安全软件/策略限制。
	tempDir, err := prepareWritableDir()
	if err != nil {
		return fmt.Errorf("无法创建可写临时目录: %w", err)
	}
	defer os.RemoveAll(tempDir)
	setupPath := filepath.Join(tempDir, "yx-daq-installer.exe")
	if err := os.WriteFile(setupPath, installer, 0700); err != nil {
		return fmt.Errorf("无法释放安装程序: %w", err)
	}

	cmd := exec.Command(setupPath, os.Args[1:]...)
	cmd.Env = append(os.Environ(), "TEMP="+tempDir, "TMP="+tempDir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("安装程序退出失败: %w", err)
	}
	return nil
}

func prepareWritableDir() (string, error) {
	var candidates []string
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		candidates = append(candidates, filepath.Join(cache, "YX-DAQ-Setup"))
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "yx-daq-setup-temp"))
	}
	candidates = append(candidates, filepath.Join(os.TempDir(), "YX-DAQ-Setup"))

	var lastErr error
	for _, dir := range candidates {
		if err := os.MkdirAll(dir, 0700); err != nil {
			lastErr = err
			continue
		}
		// NSIS 会锁住自己的 exe，每次启动只能释放到本次独占的子目录。
		runDir, err := os.MkdirTemp(dir, "run-")
		if err != nil {
			lastErr = err
			continue
		}
		probe := filepath.Join(runDir, ".write-test")
		if err := os.WriteFile(probe, []byte("ok"), 0600); err != nil {
			_ = os.RemoveAll(runDir)
			lastErr = err
			continue
		}
		_ = os.Remove(probe)
		return runDir, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有候选目录")
	}
	return "", lastErr
}

func fail(message string) {
	text, _ := syscall.UTF16PtrFromString(message)
	title, _ := syscall.UTF16PtrFromString("YX-DAQ Win7 安装")
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	// 错误对话框失败时无更好兜底，直接退出。
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
	os.Exit(1)
}
