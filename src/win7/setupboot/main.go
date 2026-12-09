package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// 内嵌 NSIS 安装包；构建前由 scripts/build-setup-boot.ps1 复制到本目录。
//
//go:embed yx-daq-installer.exe
var installer []byte

func main() {
	// NSIS 启动阶段必须能写 %TEMP%。这里把 TEMP 指向一个确认可写的目录，
	// 再把内嵌安装包释放到该目录并启动，避免系统 TEMP 被安全软件/策略限制。
	tempDir, err := prepareWritableDir()
	if err != nil {
		fail("无法创建可写临时目录: " + err.Error())
	}
	setupPath := filepath.Join(tempDir, "yx-daq-installer.exe")
	if err := os.WriteFile(setupPath, installer, 0700); err != nil {
		fail("无法释放安装程序: " + err.Error())
	}
	_ = os.Setenv("TEMP", tempDir)
	_ = os.Setenv("TMP", tempDir)

	cmd := exec.Command(setupPath, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fail("安装程序退出失败: " + err.Error())
	}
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
		probe := filepath.Join(dir, ".write-test")
		if err := os.WriteFile(probe, []byte("ok"), 0600); err != nil {
			lastErr = err
			continue
		}
		_ = os.Remove(probe)
		return dir, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有候选目录")
	}
	return "", lastErr
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	time.Sleep(3 * time.Second)
	os.Exit(1)
}
