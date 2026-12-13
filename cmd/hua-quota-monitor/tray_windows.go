package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/lmwacn/codex-tide/assets"
)

var (
	trayModels    sync.Mutex
	trayUser      = syscall.NewLazyDLL("user32.dll")
	trayGDI       = syscall.NewLazyDLL("gdi32.dll")
	trayKernel    = syscall.NewLazyDLL("kernel32.dll")
	trayNotify    = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	trayPost      = trayUser.NewProc("PostMessageW")
	trayDefault   = trayUser.NewProc("DefWindowProcW")
	trayGetCursor = trayUser.NewProc("GetCursorPos")
	trayClass     = trayText("Codex.Tide.Widget")
	trayHandle    atomic.Uintptr
	trayLast      atomic.Pointer[string]
	traySettings  atomic.Pointer[widgetPreferences]
	trayQueued    atomic.Bool
	trayMutex     syscall.Handle
	tray          widgetWindow
)

const (
	trayCallback = 0x8000 + 110
	trayUpdate   = trayCallback + 1
	trayOpen     = trayCallback + 2
	trayQuit     = trayCallback + 3
	trayWidget   = trayCallback + 4
)

type trayPoint struct{ X, Y int32 }
type trayRect struct{ Left, Top, Right, Bottom int32 }
type trayMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          trayPoint
	Private        uint32
}

type trayIconData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, StateMask   uint32
	Info               [256]uint16
	Version            uint32
	InfoTitle          [64]uint16
	InfoFlags          uint32
	GUID               [16]byte
	BalloonIcon        uintptr
}

type widgetPreferences struct {
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Locked     bool   `json:"locked"`
	Hidden     bool   `json:"hidden"`
	Style      string `json:"style"`
	Appearance string `json:"appearance"`
}

type trayModel struct {
	Remaining *int        `json:"remaining"`
	Title     string      `json:"title"`
	Items     []menuEntry `json:"items"`
}

// 窗口、菜单和 GDI 对象仅由消息循环线程持有。
type widgetWindow struct {
	hwnd, icon, mark, font        uintptr
	taskbarCreated                uint32
	dpi, width, height            int32
	model                         trayModel
	prefs                         widgetPreferences
	pressed, dragging, registered bool
	origin, offset                trayPoint
	hovered, fullScreen           bool
	alpha                         int
	ring                          []uint32
}

func trayText(value string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(value, "\x00", "�"))
	return p
}

func acquireInstance() (bool, error) {
	h, _, err := trayKernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(trayText(`Local\Codex.Tide.Tray`))))
	if h == 0 {
		return false, fmt.Errorf("创建 Tide 单实例锁失败：%w", err)
	}
	if errors.Is(err, syscall.ERROR_ALREADY_EXISTS) {
		syscall.CloseHandle(syscall.Handle(h))
		hwnd, _, _ := trayUser.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(trayClass)), 0)
		if hwnd != 0 {
			trayPost.Call(hwnd, trayOpen, 0, 0)
		}
		return false, nil
	}
	trayMutex = syscall.Handle(h)
	return true, nil
}

func traySend(message uintptr, wp uintptr) {
	if hwnd := trayHandle.Load(); hwnd != 0 {
		trayPost.Call(hwnd, message, wp, 0)
	}
}

func showWindowsPanelFromTray() { traySend(trayOpen, 0) }
func quitNative()               { traySend(trayQuit, 0) }

func updateNative(encoded string) {
	trayModels.Lock()
	trayLast.Store(&encoded)
	updateWindowsPanel(encoded)
	trayModels.Unlock()
	if trayHandle.Load() != 0 && !trayQueued.Swap(true) {
		traySend(trayUpdate, 0)
	}
}

func windowsWidgetState() map[string]any {
	p := traySettings.Load()
	if p == nil {
		p = &widgetPreferences{Style: "ring", Appearance: "readable"}
	}
	return map[string]any{"style": p.Style, "locked": p.Locked, "hidden": p.Hidden, "appearance": p.Appearance}
}

var widgetCommands = []string{"widget-toggle", "widget-lock", "widget-left", "widget-right", "widget-ring", "widget-minimal", "widget-capsule", "widget-readable", "widget-translucent"}

func windowsWidgetAction(op string) bool {
	for index, command := range widgetCommands {
		if op == command {
			traySend(trayWidget, uintptr(index))
			return true
		}
	}
	return false
}

func widgetFile() string { return filepath.Join(controller.store.root, "windows-widget.json") }

func (t *widgetWindow) publish(save bool) {
	p := t.prefs
	traySettings.Store(&p)
	if save {
		raw, err := json.Marshal(p)
		if err == nil {
			err = writePrivate(widgetFile(), raw)
		}
		if err != nil {
			go displayMessage("悬浮球设置保存失败", err.Error())
		}
	}
	// 保证悬浮球设置刷新不会用上一帧替换刚到达的账号状态。
	trayModels.Lock()
	if model := trayLast.Load(); model != nil {
		updateWindowsPanel(*model)
	}
	trayModels.Unlock()
}

func trayLoadIcon(png []byte, size uintptr) uintptr {
	h, _, _ := trayUser.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)), 1, 0x30000, size, size, 0)
	return h
}

func notifyReset(title, detail string) {
	hwnd := trayHandle.Load()
	if hwnd == 0 {
		fmt.Fprintln(os.Stderr, "Tide 托盘未就绪，无法发送重置卡通知")
		return
	}
	go func() {
		n := trayIconData{Window: hwnd, ID: 1, Flags: 0x10, InfoFlags: 1}
		n.Size = uint32(unsafe.Sizeof(n))
		copyTrayMessage(n.InfoTitle[:], title)
		copyTrayMessage(n.Info[:], detail)
		if ok, _, err := trayNotify.Call(1, uintptr(unsafe.Pointer(&n))); ok == 0 {
			fmt.Fprintln(os.Stderr, "重置卡通知发送失败", err)
		}
	}()
}

func copyTrayMessage(dst []uint16, value string) {
	units, _ := syscall.UTF16FromString(strings.ReplaceAll(value, "\x00", "�"))
	n := copy(dst[:len(dst)-1], units)
	if n > 0 && dst[n-1] >= 0xd800 && dst[n-1] <= 0xdbff {
		n--
	}
	dst[n] = 0
}

func (t *widgetWindow) notify(op uintptr) bool {
	n := trayIconData{Window: t.hwnd, ID: 1, Flags: 7, Message: trayCallback, Icon: t.icon}
	n.Size = uint32(unsafe.Sizeof(n))
	title := "Tide · " + t.model.Title
	copyTrayMessage(n.Tip[:], title)
	ok, _, _ := trayNotify.Call(op, uintptr(unsafe.Pointer(&n)))
	return ok != 0
}

func (t *widgetWindow) register() {
	t.registered = t.notify(0) || t.notify(1)
	if t.registered {
		trayUser.NewProc("KillTimer").Call(t.hwnd, 1)
	} else {
		// 登录时 Explorer 可能尚未创建任务栏，先保留悬浮球入口。
		trayUser.NewProc("SetTimer").Call(t.hwnd, 1, 3000, 0)
	}
	t.show()
}

func (t *widgetWindow) show() {
	var mode uintptr = 4
	if (t.prefs.Hidden || t.fullScreen) && t.registered {
		mode = 0
	}
	trayUser.NewProc("ShowWindow").Call(t.hwnd, mode)
}

func (t *widgetWindow) refresh() {
	trayQueued.Store(false)
	encoded := trayLast.Load()
	if encoded == nil {
		return
	}
	previous := t.model
	var next trayModel
	if err := json.Unmarshal([]byte(*encoded), &next); err != nil {
		go displayMessage("Tide 无法读取菜单数据", err.Error())
		return
	}
	t.model = next
	if previous.Title != t.model.Title || previous.percent() != t.model.percent() {
		t.layout()
		if t.registered && !t.notify(1) {
			t.register()
		}
	}
}

func runNative() {
	if trayMutex != 0 {
		defer syscall.CloseHandle(trayMutex)
	}
	if err := tray.run(); err != nil {
		displayMessage("Tide 启动失败", err.Error())
	}
}

func (t *widgetWindow) run() error {
	awareness := trayUser.NewProc("SetProcessDpiAwarenessContext")
	if awareness.Find() == nil {
		awareness.Call(^uintptr(3))
	}
	instance, _, _ := trayKernel.NewProc("GetModuleHandleW").Call(0)
	t.icon = trayLoadIcon(assets.AppIcon, 32)
	if t.icon == 0 {
		return errors.New("无法加载 Tide 图标")
	}
	defer trayUser.NewProc("DestroyIcon").Call(t.icon)
	t.mark = trayLoadIcon(assets.MenubarIcon, 64)
	if t.mark != 0 {
		defer trayUser.NewProc("DestroyIcon").Call(t.mark)
	}
	class := struct {
		Style                              uint32
		Proc                               uintptr
		ClassExtra, WindowExtra            int32
		Instance, Icon, Cursor, Background uintptr
		Menu, Name                         *uint16
	}{Style: 8, Proc: syscall.NewCallback(trayWindowProc), Instance: instance, Icon: t.icon, Name: trayClass}
	if id, _, err := trayUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class))); id == 0 {
		return err
	}
	message, _, _ := trayUser.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayText("TaskbarCreated"))))
	t.taskbarCreated = uint32(message)
	saved, err := readRegular(widgetFile())
	if err == nil {
		err = json.Unmarshal(saved, &t.prefs)
	}
	if err != nil {
		t.prefs = widgetPreferences{Style: "ring"}
		if !os.IsNotExist(err) {
			go displayMessage("无法读取悬浮球设置", err.Error())
		}
	}
	t.prefs.normalize()
	savedX, savedY := t.prefs.X, t.prefs.Y
	t.model.Title = "—"
	// 无边框、置顶、可调透明度且不出现在任务切换列表。
	hwnd, _, createErr := trayUser.NewProc("CreateWindowExW").Call(0x80088, uintptr(unsafe.Pointer(trayClass)), uintptr(unsafe.Pointer(trayText("Tide"))), 0x80000000, 0, 0, 128, 32, 0, 0, instance, 0)
	if hwnd == 0 {
		return createErr
	}
	t.hwnd = hwnd
	trayHandle.Store(hwnd)
	defer trayHandle.Store(0)
	defer func() {
		if t.font != 0 {
			trayGDI.NewProc("DeleteObject").Call(t.font)
		}
	}()
	t.layout()
	t.refresh()
	if err != nil {
		t.place(false)
	} else {
		t.move(savedX, savedY)
	}
	t.fullScreen = t.covered()
	trayUser.NewProc("SetTimer").Call(t.hwnd, widgetScreenTimer, 800, 0)
	t.publish(false)
	t.register()
	var msg trayMessage
	get := trayUser.NewProc("GetMessageW")
	translate := trayUser.NewProc("TranslateMessage")
	dispatch := trayUser.NewProc("DispatchMessageW")
	for {
		n, _, err := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(n) == -1 {
			return err
		}
		if n == 0 {
			return nil
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func trayCursor() trayPoint {
	var p trayPoint
	trayGetCursor.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

func trayWindowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	t := &tray
	if hwnd != t.hwnd || hwnd == 0 {
		return trayDef(hwnd, msg, wp, lp)
	}
	if msg != 0 && msg == t.taskbarCreated {
		t.register()
		return 0
	}
	switch msg {
	case trayCallback:
		switch lp {
		case 0x202:
			t.open()
		case 0x205:
			t.menu()
		}
	case trayUpdate:
		t.refresh()
	case trayOpen:
		t.open()
	case trayWidget:
		if wp < uintptr(len(widgetCommands)) {
			t.adjust(widgetCommands[wp])
		}
	case trayQuit:
		trayUser.NewProc("DestroyWindow").Call(hwnd)
	case 0x113:
		switch wp {
		case 1:
			t.register()
		case widgetClickTimer:
			trayUser.NewProc("KillTimer").Call(hwnd, wp)
			if visible, _, _ := trayUser.NewProc("IsWindowVisible").Call(panelHWND.Load()); visible != 0 && !winPanel.closing {
				winPanel.hide()
			} else {
				showWindowsPanel(t.anchor())
			}
		case widgetScreenTimer:
			t.screenChanged()
		case widgetFadeTimer:
			t.fade(false)
		}
	case 0x10:
		go handleMenuAction("quit")
	case 2:
		t.notify(2)
		trayUser.NewProc("PostQuitMessage").Call(0)
	case 0x0f:
		t.paint()
	case 0x14:
		return 1
	case 0x20:
		cursorID := uintptr(32512)
		if !t.prefs.Locked {
			cursorID = 32646
		}
		cursor, _, _ := trayUser.NewProc("LoadCursorW").Call(0, cursorID)
		trayUser.NewProc("SetCursor").Call(cursor)
		return 1
	case 0x21:
		// 点击悬浮球时先保留面板焦点，单击与双击由定时器区分。
		return 3
	case 0x201:
		t.origin = trayCursor()
		t.offset = trayPoint{t.origin.X - t.prefs.X, t.origin.Y - t.prefs.Y}
		t.pressed, t.dragging = true, false
		trayUser.NewProc("SetCapture").Call(hwnd)
	case 0x203:
		trayUser.NewProc("KillTimer").Call(hwnd, widgetClickTimer)
		go handleMenuAction("refresh")
	case 0x2a3:
		t.hover(false)
	case 0x200:
		t.hover(true)
		if t.pressed && !t.prefs.Locked {
			p := trayCursor()
			dx, dy := p.X-t.origin.X, p.Y-t.origin.Y
			if t.dragging || dx >= 5 || dy >= 5 || dx <= -5 || dy <= -5 {
				t.dragging = true
				t.move(p.X-t.offset.X, p.Y-t.offset.Y)
			}
		}
	case 0x202:
		if t.pressed {
			moved := t.dragging
			t.pressed, t.dragging = false, false
			trayUser.NewProc("ReleaseCapture").Call()
			if moved {
				t.snap()
				t.hover(false)
				t.publish(true)
			} else {
				delay, _, _ := trayUser.NewProc("GetDoubleClickTime").Call()
				trayUser.NewProc("SetTimer").Call(hwnd, widgetClickTimer, delay, 0)
			}
		}
	case 0x215:
		t.pressed, t.dragging = false, false
	case 0x205:
		t.menu()
	case 0x2e0, 0x7e:
		t.layout()
	default:
		return trayDef(hwnd, msg, wp, lp)
	}
	return 0
}

func trayDef(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := trayDefault.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func (t *widgetWindow) open() {
	p := trayCursor()
	showWindowsPanel(trayRect{p.X, p.Y, p.X + 1, p.Y + 1})
}

func (t *widgetWindow) scale(v int32) int32 { return (v*t.dpi + 48) / 96 }

func (t *widgetWindow) layout() {
	dpi := trayUser.NewProc("GetDpiForWindow")
	t.dpi = 96
	if dpi.Find() == nil {
		if n, _, _ := dpi.Call(t.hwnd); n > 0 {
			t.dpi = int32(n)
		}
	}
	fontSize := int32(14)
	if t.prefs.Style == "ring" && t.model.percent() == "100%" {
		fontSize = 12
	}
	font, _, _ := trayGDI.NewProc("CreateFontW").Call(uintptr(-t.scale(fontSize)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(trayText("Microsoft YaHei UI"))))
	if t.font != 0 {
		trayGDI.NewProc("DeleteObject").Call(t.font)
	}
	t.font = font
	dc, _, _ := trayUser.NewProc("GetDC").Call(t.hwnd)
	old, _, _ := trayGDI.NewProc("SelectObject").Call(dc, font)
	var text trayRect
	trayUser.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(trayText(t.model.Title))), ^uintptr(0), uintptr(unsafe.Pointer(&text)), 0xC20)
	trayGDI.NewProc("SelectObject").Call(dc, old)
	trayUser.NewProc("ReleaseDC").Call(t.hwnd, dc)
	t.ring = nil
	switch t.prefs.Style {
	case "ring":
		t.width, t.height = t.scale(52), t.scale(52)
	case "minimal":
		t.width, t.height = t.scale(58), t.scale(28)
	default:
		t.width, t.height = max(t.scale(76), text.Right+t.scale(45)), t.scale(32)
	}
	t.move(t.prefs.X, t.prefs.Y)
	radius := uintptr(t.height)
	region, _, _ := trayGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(t.width+1), uintptr(t.height+1), radius, radius)
	if region != 0 {
		if ok, _, _ := trayUser.NewProc("SetWindowRgn").Call(t.hwnd, region, 1); ok == 0 {
			trayGDI.NewProc("DeleteObject").Call(region)
		}
	}
	t.fade(true)
	trayUser.NewProc("InvalidateRect").Call(t.hwnd, 0, 1)
}

func (t *widgetWindow) paint() {
	var ps struct {
		DC                 uintptr
		Erase              int32
		Rect               trayRect
		Restore, IncUpdate int32
		Reserved           [32]byte
	}
	dc, _, _ := trayUser.NewProc("BeginPaint").Call(t.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer trayUser.NewProc("EndPaint").Call(t.hwnd, uintptr(unsafe.Pointer(&ps)))
	rect := trayRect{Right: t.width, Bottom: t.height}
	if t.prefs.Style != "capsule" {
		t.paintBall(dc, rect)
		return
	}
	brush, _, _ := trayGDI.NewProc("CreateSolidBrush").Call(0x382b22)
	trayUser.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rect)), brush)
	trayGDI.NewProc("DeleteObject").Call(brush)
	size := uintptr(t.scale(21))
	mark := t.mark
	if mark == 0 {
		mark = t.icon
	}
	trayUser.NewProc("DrawIconEx").Call(dc, uintptr(t.scale(8)), uintptr(t.scale(5)), mark, size, size, 0, 0, 3)
	old, _, _ := trayGDI.NewProc("SelectObject").Call(dc, t.font)
	trayGDI.NewProc("SetBkMode").Call(dc, 1)
	trayGDI.NewProc("SetTextColor").Call(dc, 0xffffff)
	rect.Left = t.scale(34)
	trayUser.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(trayText(t.model.Title))), ^uintptr(0), uintptr(unsafe.Pointer(&rect)), 0x824)
	trayGDI.NewProc("SelectObject").Call(dc, old)
}

func (t *widgetWindow) move(x, y int32) {
	r := trayRect{Left: x, Top: y, Right: x + t.width, Bottom: y + t.height}
	if m, ok := monitorAt(r); ok {
		bounds := m.Work
		if t.prefs.Style == "capsule" {
			bounds = m.Bounds
		}
		x = max(bounds.Left, min(x, bounds.Right-t.width))
		y = max(bounds.Top, min(y, bounds.Bottom-t.height))
	}
	t.prefs.X, t.prefs.Y = x, y
	trayUser.NewProc("SetWindowPos").Call(t.hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(t.width), uintptr(t.height), 0x10)
}

func (t *widgetWindow) place(left bool) {
	if m, ok := monitorAt(t.anchor()); ok {
		x := m.Work.Right - t.width - t.scale(8)
		if left {
			x = m.Work.Left + t.scale(8)
		}
		t.move(x, m.Work.Top+(m.Work.Bottom-m.Work.Top-t.height)/2)
	}
}

func (t *widgetWindow) adjust(op string) {
	switch op {
	case "widget-toggle":
		t.prefs.Hidden = !t.prefs.Hidden
	case "widget-lock":
		t.prefs.Locked = !t.prefs.Locked
		t.prefs.Hidden = false
	case "widget-left", "widget-right":
		t.place(op == "widget-left")
		t.prefs.Hidden = false
	case "widget-ring", "widget-minimal", "widget-capsule":
		t.prefs.Style = strings.TrimPrefix(op, "widget-")
		t.layout()
	case "widget-readable", "widget-translucent":
		t.prefs.Appearance = strings.TrimPrefix(op, "widget-")
		t.layout()
	}
	t.show()
	t.publish(true)
}

func trayMenu(entries []menuEntry, actions *[]string) uintptr {
	menu, _, _ := trayUser.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return 0
	}
	appendItem := trayUser.NewProc("AppendMenuW")
	for _, item := range entries {
		var flags, id uintptr
		switch {
		case item.Separator:
			flags = 0x800
		case len(item.Children) > 0:
			id = trayMenu(item.Children, actions)
			if id == 0 {
				continue
			}
			flags = 0x10
		case item.Action == "":
			flags = 3
		default:
			*actions = append(*actions, item.Action)
			id = uintptr(len(*actions))
		}
		if item.Checked {
			flags |= 8
		}
		title := strings.ReplaceAll(item.Title, "&", "&&")
		if ok, _, _ := appendItem.Call(menu, flags, id, uintptr(unsafe.Pointer(trayText(title)))); ok == 0 && flags&0x10 != 0 {
			trayUser.NewProc("DestroyMenu").Call(id)
		}
	}
	return menu
}

func (t *widgetWindow) menu() {
	lock, visibility := "解除位置锁定", "隐藏悬浮球"
	if !t.prefs.Locked {
		lock = "固定当前位置"
	}
	if t.prefs.Hidden {
		visibility = "显示悬浮球"
	}
	widget := []menuEntry{
		action(visibility, "widget-toggle"), action(lock, "widget-lock"),
		action("移到屏幕左侧", "widget-left"), action("移到屏幕右侧", "widget-right"), divider(),
		{Title: "圆环", Action: "widget-ring", Checked: t.prefs.Style == "ring"},
		{Title: "胶囊", Action: "widget-capsule", Checked: t.prefs.Style == "capsule"},
		{Title: "极简", Action: "widget-minimal", Checked: t.prefs.Style == "minimal"}, divider(),
		{Title: "清晰背景", Action: "widget-readable", Checked: t.prefs.Appearance == "readable"},
		{Title: "半透明背景", Action: "widget-translucent", Checked: t.prefs.Appearance == "translucent"},
	}
	items := []menuEntry{action("打开 Tide", "tray-open"), {Title: "悬浮球", Children: widget}, divider()}
	items = append(items, t.model.Items...)
	if len(t.model.Items) == 0 {
		items = append(items, action("退出 Tide", "quit"))
	}
	var actions []string
	menu := trayMenu(items, &actions)
	if menu == 0 {
		return
	}
	defer trayUser.NewProc("DestroyMenu").Call(menu)
	p := trayCursor()
	trayUser.NewProc("SetForegroundWindow").Call(t.hwnd)
	id, _, _ := trayUser.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(p.X), uintptr(p.Y), 0, t.hwnd, 0)
	trayPost.Call(t.hwnd, 0, 0, 0)
	if id == 0 || id > uintptr(len(actions)) {
		return
	}
	op := actions[id-1]
	switch op {
	case "tray-open":
		t.open()
	default:
		if !windowsWidgetAction(op) {
			go handleMenuAction(op)
		}
	}
}
