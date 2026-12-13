package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func configureCodexProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func codexPath(binary string) string { return filepath.Dir(binary) + ";" + os.Getenv("PATH") }
func stopLogin(cmd *exec.Cmd)        { cmd.Process.Kill() }

func nativeCLI(paths ...string) string {
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// npm 在 Windows 中暴露 .cmd 启动器。直接定位它安装的原生程序，保证能取消对应的 app-server。
func npmCLI(prefix string) string {
	if !filepath.IsAbs(prefix) {
		return ""
	}
	target, arch := "x86_64-pc-windows-msvc", "x64"
	if runtime.GOARCH == "arm64" {
		target, arch = "aarch64-pc-windows-msvc", "arm64"
	}
	scope := filepath.Join(prefix, "node_modules", "@openai")
	vendor := filepath.Join("vendor", target, "codex", "codex.exe")
	name := "codex-win32-" + arch
	return nativeCLI(filepath.Join(scope, name, vendor), filepath.Join(scope, "codex", "node_modules", "@openai", name, vendor), filepath.Join(scope, "codex", vendor))
}

func installedCLI() string {
	if path, err := exec.LookPath("codex.exe"); err == nil && filepath.IsAbs(path) {
		return path
	}
	home, _ := os.UserHomeDir()
	if binary := nativeCLI(filepath.Join(home, ".local", "bin", "codex.exe"), filepath.Join(home, ".codex", "bin", "codex.exe")); binary != "" {
		return binary
	}
	prefixes := []string{os.Getenv("NPM_CONFIG_PREFIX"), filepath.Join(os.Getenv("APPDATA"), "npm"), filepath.Join(os.Getenv("ProgramFiles"), "nodejs")}
	if shim, err := exec.LookPath("codex.cmd"); err == nil {
		prefixes = append([]string{filepath.Dir(shim)}, prefixes...)
	}
	for _, prefix := range prefixes {
		if binary := npmCLI(prefix); binary != "" {
			return binary
		}
	}
	return ""
}

func bundledCLI() string {
	for _, dir := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles")} {
		if binary := nativeCLI(filepath.Join(dir, "Codex", "resources", "codex.exe"), filepath.Join(dir, "Codex", "app", "resources", "codex.exe")); binary != "" {
			return binary
		}
	}
	// 商店包目录带版本号且通常不能枚举，只查询当前用户的安装位置。
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if !filepath.IsAbs(shell) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", `[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); Get-AppxPackage -Name OpenAI.Codex | Select-Object -ExpandProperty InstallLocation`)
	configureCodexProcess(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, dir := range strings.Split(string(output), "\n") {
		dir = strings.TrimSpace(dir)
		if binary := nativeCLI(filepath.Join(dir, "app", "resources", "codex.exe"), filepath.Join(dir, "resources", "codex.exe")); binary != "" {
			return binary
		}
	}
	return ""
}

var errNoWindowsCLI = errors.New("未找到 Codex CLI，请安装 Codex 桌面端或将 codex.exe 加入 PATH")

func findCLI() (string, error) {
	if binary := installedCLI(); binary != "" {
		return binary, nil
	}
	if binary := bundledCLI(); binary != "" {
		return binary, nil
	}
	return "", errNoWindowsCLI
}

var processIDToSessionID = syscall.NewLazyDLL("kernel32.dll").NewProc("ProcessIdToSessionId")

func windowsSessionID(pid uint32) (uint32, error) {
	var id uint32
	if ok, _, err := processIDToSessionID.Call(uintptr(pid), uintptr(unsafe.Pointer(&id))); ok == 0 {
		return 0, err
	}
	return id, nil
}

func windowsCodexProcess(name string) bool {
	switch strings.ToLower(name) {
	case "codex.exe", "chatgpt.exe", "codex-app-server.exe", "codex-x86_64-pc-windows-msvc.exe", "codex-aarch64-pc-windows-msvc.exe":
		return true
	}
	return false
}

func windowsCodexRunning() (bool, error) {
	pid := uint32(os.Getpid())
	session, err := windowsSessionID(pid)
	if err != nil {
		return false, err
	}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer syscall.CloseHandle(snap)
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = syscall.Process32First(snap, &p); err == nil; err = syscall.Process32Next(snap, &p) {
		// Tide 本身会临时启动 Codex 网页授权服务，不能把它当作用户会话。
		if p.ProcessID == pid || p.ParentProcessID == pid || !windowsCodexProcess(syscall.UTF16ToString(p.ExeFile[:])) {
			continue
		}
		owner, e := windowsSessionID(p.ProcessID)
		if e != nil {
			return false, e
		}
		if owner == session {
			return true, nil
		}
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return false, err
	}
	return false, nil
}
