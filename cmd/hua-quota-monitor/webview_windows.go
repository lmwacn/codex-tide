package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed winui/index.html
var panelHTML string

//go:embed winui/style.css
var panelCSS string

//go:embed winui/app.js
var panelJS string

const panelUpdate = 0x8000 + 189

// WebView2、窗口和脚本调用只在托盘消息线程执行。
var panelHWND atomic.Uintptr
var panelLatest atomic.Pointer[string]
var panelQueued atomic.Bool
var winPanel webPanel

type webPanel struct {
	hwnd                    uintptr
	browser                 *edge.Chromium
	nonce                   string
	ready, loading, closing bool
}

func updateWindowsPanel(encoded string) {
	panelLatest.Store(&encoded)
	if h := panelHWND.Load(); h != 0 && !panelQueued.Swap(true) {
		trayPost.Call(h, panelUpdate, 0, 0)
	}
}

func nativeAction(action string) bool {
	switch action {
	case "github":
		if err := openURL("https://github.com/lmwacn/codex-tide"); err != nil {
			displayMessage("无法打开 GitHub", err.Error())
		}
	default:
		return windowsWidgetAction(action)
	}
	return true
}

func panelRender() {
	if !winPanel.ready {
		return
	}
	raw := panelLatest.Load()
	if raw == nil {
		return
	}
	widget, _ := json.Marshal(windowsWidgetState())
	// 只有由本进程载入的本地页面才能接收模型和发送操作。
	script := "if(window.tidePage==='" + winPanel.nonce + "'){window.tideReceive(Object.assign(" + *raw + ",{widget:" + string(widget) + "}));"
	winPanel.browser.Eval(script + "}")
}

func (p *webPanel) message(message string) {
	action, ok := strings.CutPrefix(message, p.nonce+":")
	if !ok || len(action) > 65536 {
		return
	}
	switch action {
	case "ready":
		p.ready = true
		panelRender()
		p.animate(true)
	case "close":
		p.hide()
	default:
		go handleMenuAction(action)
	}
}

func panelDocument(nonce string) string {
	policy := "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'nonce-" + nonce + "'; base-uri 'none'; form-action 'none'\">"
	head := strings.Replace(panelHTML, "<head>", "<head>"+policy, 1)
	head = strings.Replace(head, `<link rel="stylesheet" href="style.css">`, "<style>"+panelCSS+"</style>", 1)
	bridge := "window.tidePage='" + nonce + "';window.tideSend=a=>window.chrome.webview.postMessage(window.tidePage+':'+a);window.addEventListener('drop',e=>e.preventDefault());"
	return strings.Replace(head, `<script src="app.js"></script>`, "<script nonce=\""+nonce+"\">"+bridge+"\n"+panelJS+"\n</script>", 1)
}

func (p *webPanel) create(x, y int) error {
	className, title := "Tide.AccountPanel", "Tide"
	exStyle, style, width, height := uintptr(0x88), uintptr(0x82000000), uintptr(360), uintptr(580)
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return err
	}
	version, err := webviewloader.GetInstalledVersion()
	if err != nil {
		return fmt.Errorf("无法加载 WebView2：%w", err)
	}
	if version == "" {
		return errors.New("请先安装 Microsoft Edge WebView2 运行时，右键托盘仍可查看额度")
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	var random [24]byte
	if _, err = rand.Read(random[:]); err != nil {
		return err
	}
	p.nonce = hex.EncodeToString(random[:])
	instance, _, _ := trayKernel.NewProc("GetModuleHandleW").Call(0)
	class := struct {
		Style                              uint32
		Proc                               uintptr
		ClassExtra, WindowExtra            int32
		Instance, Icon, Cursor, Background uintptr
		Menu, Name                         *uint16
	}{Style: 0x20000, Proc: syscall.NewCallback(panelProc), Instance: instance, Background: 6, Name: trayText(className)}
	if id, _, e := trayUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class))); id == 0 && !errors.Is(e, syscall.Errno(1410)) {
		return e
	}
	hwnd, _, e := trayUser.NewProc("CreateWindowExW").Call(exStyle, uintptr(unsafe.Pointer(class.Name)), uintptr(unsafe.Pointer(trayText(title))), style, uintptr(x), uintptr(y), width, height, 0, 0, instance, 0)
	if hwnd == 0 {
		return e
	}
	browser := edge.NewChromium()
	browser.DataPath = filepath.Join(dir, "Tide", "WebView2")
	browser.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	browser.MessageCallback = p.message
	if !browser.Embed(hwnd) {
		trayUser.NewProc("DestroyWindow").Call(hwnd)
		return errors.New("无法创建 WebView2 面板，请检查运行时与缓存目录")
	}
	if settings, e := browser.GetSettings(); e == nil {
		settings.PutAreDevToolsEnabled(false)
		settings.PutAreDefaultContextMenusEnabled(false)
		settings.PutIsStatusBarEnabled(false)
		settings.PutIsZoomControlEnabled(false)
	}
	p.browser, p.hwnd = browser, hwnd
	panelHWND.Store(hwnd)
	browser.NavigateToString(panelDocument(p.nonce))
	return nil
}

func panelOrigin(anchor, work trayRect, w, h, gap int32) trayPoint {
	x := anchor.Left + (anchor.Right-anchor.Left-w)/2
	y := anchor.Top + (anchor.Bottom-anchor.Top-h)/2
	switch {
	case anchor.Top-h-gap >= work.Top && (anchor.Bottom-anchor.Top <= 1 || work.Bottom-anchor.Bottom < min(anchor.Left-work.Left, work.Right-anchor.Right)):
		y = anchor.Top - h - gap
	case anchor.Bottom+h+gap <= work.Bottom && (anchor.Bottom-anchor.Top <= 1 || anchor.Top-work.Top < min(anchor.Left-work.Left, work.Right-anchor.Right)):
		y = anchor.Bottom + gap
	case anchor.Right+w+gap <= work.Right && anchor.Left-work.Left <= work.Right-anchor.Right:
		x = anchor.Right + gap
	case anchor.Left-w-gap >= work.Left:
		x = anchor.Left - w - gap
	case anchor.Top-h-gap >= work.Top:
		y = anchor.Top - h - gap
	default:
		y = anchor.Bottom + gap
	}
	return trayPoint{max(work.Left+6, min(x, work.Right-w-6)), max(work.Top+6, min(y, work.Bottom-h-6))}
}

const panelCloseTimer = 11

func (p *webPanel) animate(open bool) {
	if p.ready {
		p.browser.Eval(fmt.Sprintf("if(window.tidePage==='%s')window.tideTransition?.(%t)", p.nonce, open))
	}
}

func (p *webPanel) hide() {
	if p.closing {
		return
	}
	p.closing = true
	p.animate(false)
	trayUser.NewProc("SetTimer").Call(p.hwnd, panelCloseTimer, 105, 0)
}

func showWindowsPanel(anchor trayRect) {
	x, y := int(anchor.Left), int(anchor.Top)
	if winPanel.loading {
		return
	}
	if panelHWND.Load() == 0 {
		winPanel.loading = true
		err := winPanel.create(x, y)
		winPanel.loading = false
		if err != nil {
			displayMessage("Tide 面板", err.Error())
			return
		}
	}
	hwnd := panelHWND.Load()
	info, ok := monitorAt(anchor)
	if !ok {
		return
	}
	if winPanel.closing {
		winPanel.closing = false
		trayUser.NewProc("KillTimer").Call(hwnd, panelCloseTimer)
	}
	// 先移动到目标显示器，再按该屏幕的 DPI 计算可见区域。
	trayUser.NewProc("SetWindowPos").Call(hwnd, ^uintptr(0), uintptr(x), uintptr(y), 0, 0, 0x11)
	dpi := uintptr(96)
	if get := trayUser.NewProc("GetDpiForWindow"); get.Find() == nil {
		if n, _, _ := get.Call(hwnd); n != 0 {
			dpi = n
		}
	}
	scale := func(v int) int { return (v*int(dpi) + 48) / 96 }
	work := info.Work
	w := min(scale(360), int(work.Right-work.Left)-12)
	h := min(scale(580), int(work.Bottom-work.Top)-12)
	origin := panelOrigin(anchor, work, int32(w), int32(h), int32(scale(10)))
	left, top := origin.X, origin.Y
	region, _, _ := trayGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(scale(22)), uintptr(scale(22)))
	if region != 0 {
		if ok, _, _ := trayUser.NewProc("SetWindowRgn").Call(hwnd, region, 1); ok == 0 {
			trayGDI.NewProc("DeleteObject").Call(region)
		}
	}
	trayUser.NewProc("SetWindowPos").Call(hwnd, ^uintptr(0), uintptr(left), uintptr(top), uintptr(w), uintptr(h), 0x40)
	trayUser.NewProc("SetForegroundWindow").Call(hwnd)
	winPanel.browser.Resize()
	winPanel.browser.Focus()
	panelRender()
	winPanel.animate(true)
}

func panelProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case panelUpdate:
		panelQueued.Store(false)
		panelRender()
		return 0
	case 0x10:
		winPanel.hide()
		return 0
	case 0x06:
		if hwnd == winPanel.hwnd && wp&0xffff == 0 {
			winPanel.hide()
		}
	case 0x113:
		if wp == panelCloseTimer {
			trayUser.NewProc("KillTimer").Call(hwnd, wp)
			if winPanel.closing {
				trayUser.NewProc("ShowWindow").Call(hwnd, 0)
				winPanel.closing = false
			}
			return 0
		}
	case 5:
		if hwnd == winPanel.hwnd && winPanel.browser != nil {
			winPanel.browser.Resize()
		}
	}
	return trayDef(hwnd, msg, wp, lp)
}
