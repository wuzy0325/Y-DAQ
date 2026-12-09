package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConcurrentLaunchesKeepSeparateInstallers(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	first, err := prepareWritableDir()
	if err != nil {
		t.Fatal(err)
	}
	name := "yx-daq-installer.exe"
	if err := os.WriteFile(filepath.Join(first, name), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := prepareWritableDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, name), []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(first, name)); err != nil || string(got) != "first" {
		t.Fatalf("第二次启动改动了第一份安装程序: 内容 %q, 错误 %v", got, err)
	}
}
