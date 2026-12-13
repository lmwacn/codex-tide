package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWindowsNativeCLI(t *testing.T) {
	dir := t.TempDir()
	target := "x86_64-pc-windows-msvc"
	if runtime.GOARCH == "arm64" {
		target = "aarch64-pc-windows-msvc"
	}
	cli := filepath.Join(dir, "node_modules", "@openai", "codex", "vendor", target, "codex", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(cli), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := npmCLI(dir); got != cli {
		t.Fatal(got)
	}
}

func TestWindowsProcessNames(t *testing.T) {
	for name, want := range map[string]bool{"Codex.exe": true, "CHATGPT.EXE": true, "codex-x86_64-pc-windows-msvc.exe": true, "codex-aarch64-pc-windows-msvc.exe": true, "codex-app-server.exe": true, "mycodex.exe": false, "codex-updater.exe": false, "Tide.exe": false} {
		if windowsCodexProcess(name) != want {
			t.Error(name)
		}
	}
	if _, err := windowsSessionID(uint32(os.Getpid())); err != nil {
		t.Fatal(err)
	}
}
