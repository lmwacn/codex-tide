package main

import (
	"fmt"
	"math"
	"syscall"
	"unsafe"
)

const (
	widgetClickTimer  = 2
	widgetScreenTimer = 3
	widgetFadeTimer   = 4
)

func (p *widgetPreferences) normalize() {
	// 升级用户沿用原悬浮条，保留其任务栏坐标和背景偏好。
	switch p.Style {
	case "ring", "capsule", "minimal":
	case "":
		p.Style = "capsule"
	default:
		p.Style = "ring"
	}
	if p.Appearance != "translucent" {
		p.Appearance = "readable"
	}
}

func (m trayModel) percent() string {
	if m.Remaining == nil {
		return "—"
	}
	return fmt.Sprintf("%d%%", max(0, min(100, *m.Remaining)))
}

func ringColor(value int) uint32 {
	switch {
	case value < 0:
		return 0x959CA7
	case value <= 10:
		return 0xED4843
	case value <= 25:
		return 0xE9A109
	default:
		return 0x22B85D
	}
}

// 按窗口物理尺寸画圆环，像素覆盖率用于平滑边缘。DIB 像素为 0x00RRGGBB。
func ringPixels(size int, value int) []uint32 {
	pixels := make([]uint32, size*size)
	center := float64(size) / 2
	radius := center * 0.815
	half := center * 0.077
	end := float64(max(0, min(value, 100))) * math.Pi / 50
	ex, ey := radius*math.Sin(end), -radius*math.Cos(end)
	tone := ringColor(value)
	blend := func(bg, fg uint32, coverage float64) uint32 {
		if coverage <= 0 {
			return bg
		}
		if coverage >= 1 {
			return fg
		}
		t := uint32(coverage * 256)
		return ((((bg&0xff00ff)*(256-t) + (fg&0xff00ff)*t) >> 8) & 0xff00ff) | ((((bg&0xff00)*(256-t) + (fg&0xff00)*t) >> 8) & 0xff00)
	}
	for y := 0; y < size; y++ {
		dy := float64(y) + .5 - center
		for x := 0; x < size; x++ {
			dx := float64(x) + .5 - center
			r := math.Hypot(dx, dy)
			dist := math.Abs(r - radius)
			px := blend(0xffffff, 0xdfe4ea, r-center+1.4)
			if dist < half+.5 {
				px = blend(px, 0xe6e9ee, half+.5-dist)
				if value > 0 {
					angle := math.Atan2(dx, -dy)
					if angle < 0 {
						angle += 2 * math.Pi
					}
					if angle > end {
						dist = min(math.Hypot(dx, dy+radius), math.Hypot(dx-ex, dy-ey))
					}
					px = blend(px, tone, half+.5-dist)
				}
			}
			pixels[y*size+x] = px
		}
	}
	return pixels
}

func (t *widgetWindow) paintBall(dc uintptr, rect trayRect) {
	value := -1
	if t.model.Remaining != nil {
		value = *t.model.Remaining
	}
	if t.prefs.Style == "ring" {
		if len(t.ring) == 0 {
			t.ring = ringPixels(int(t.width), value)
		}
		// BI_RGB，负高度指定从上到下排列。
		header := [10]uint32{40, uint32(t.width), uint32(-t.height), 32<<16 | 1}
		trayGDI.NewProc("SetDIBitsToDevice").Call(dc, 0, 0, uintptr(t.width), uintptr(t.height), 0, 0, 0, uintptr(t.height), uintptr(unsafe.Pointer(&t.ring[0])), uintptr(unsafe.Pointer(&header[0])), 0)
	} else {
		white, _, _ := trayGDI.NewProc("GetStockObject").Call(0)
		trayUser.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rect)), white)
	}
	color := uintptr(0x39291d)
	switch {
	case value < 0:
		color = 0x796e64
	case value <= 10:
		color = 0x2830c9
	case value <= 25:
		color = 0x005695
	case t.prefs.Style == "minimal":
		color = 0x337b0e
	}
	old, _, _ := trayGDI.NewProc("SelectObject").Call(dc, t.font)
	trayGDI.NewProc("SetBkMode").Call(dc, 1)
	trayGDI.NewProc("SetTextColor").Call(dc, color)
	trayUser.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(trayText(t.model.percent()))), ^uintptr(0), uintptr(unsafe.Pointer(&rect)), 0x825)
	trayGDI.NewProc("SelectObject").Call(dc, old)
}

type trayMonitor struct {
	Size         uint32
	Bounds, Work trayRect
	Flags        uint32
}

func monitorAt(r trayRect) (trayMonitor, bool) {
	h, _, _ := trayUser.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&r)), 2)
	var m trayMonitor
	m.Size = uint32(unsafe.Sizeof(m))
	ok, _, _ := trayUser.NewProc("GetMonitorInfoW").Call(h, uintptr(unsafe.Pointer(&m)))
	return m, ok != 0
}

func (t *widgetWindow) anchor() trayRect {
	x, y := t.prefs.X, t.prefs.Y
	return trayRect{x, y, x + t.width, y + t.height}
}

func snapWidget(r, work trayRect, gap int32) trayPoint {
	x, y, w, h := r.Left, r.Top, r.Right-r.Left, r.Bottom-r.Top
	left, right := work.Left+gap, work.Right-gap-w
	top, bottom := work.Top+gap, work.Bottom-gap-h
	x, y = max(left, min(right, x)), max(top, min(bottom, y))
	switch min(x-left, right-x, y-top, bottom-y) {
	case x - left:
		x = left
	case right - x:
		x = right
	case y - top:
		y = top
	default:
		y = bottom
	}
	return trayPoint{x, y}
}

func (t *widgetWindow) snap() {
	r := t.anchor()
	if m, ok := monitorAt(r); ok {
		p := snapWidget(r, m.Work, t.scale(8))
		t.move(p.X, p.Y)
	}
}

func (t *widgetWindow) covered() bool {
	if t.prefs.Hidden || t.pressed || t.hovered {
		return false
	}
	h, _, _ := trayUser.NewProc("GetForegroundWindow").Call()
	if h == 0 || h == t.hwnd || h == panelHWND.Load() {
		return false
	}
	var r trayRect
	if ok, _, _ := trayUser.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	m, ok := monitorAt(t.anchor())
	if !ok || r.Left > m.Bounds.Left || r.Right < m.Bounds.Right || r.Top > m.Bounds.Top || r.Bottom < m.Bounds.Bottom {
		return false
	}
	// 最大化窗口的不可见调整边框与桌面背景都可能覆盖整块屏幕。
	var name [64]uint16
	trayUser.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	switch syscall.UTF16ToString(name[:]) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return false
	}
	return true
}

func (t *widgetWindow) screenChanged() {
	if hidden := t.covered(); hidden != t.fullScreen {
		t.fullScreen = hidden
		t.show()
	}
}

func (t *widgetWindow) targetAlpha() int {
	if t.hovered || t.dragging {
		return 255
	}
	if t.prefs.Appearance == "translucent" {
		return 180
	}
	return 232
}

func (t *widgetWindow) fade(immediate bool) {
	target := t.targetAlpha()
	if immediate || t.alpha == 0 {
		t.alpha = target
	} else {
		t.alpha += max(-12, min(12, target-t.alpha))
	}
	trayUser.NewProc("SetLayeredWindowAttributes").Call(t.hwnd, 0, uintptr(t.alpha), 2)
	if t.alpha == target {
		trayUser.NewProc("KillTimer").Call(t.hwnd, widgetFadeTimer)
	}
}

func (t *widgetWindow) hover(active bool) {
	if t.hovered == active {
		return
	}
	if active {
		event := struct {
			Size, Flags uint32
			Window      uintptr
			Time        uint32
		}{Flags: 2, Window: t.hwnd}
		event.Size = uint32(unsafe.Sizeof(event))
		if ok, _, _ := trayUser.NewProc("TrackMouseEvent").Call(uintptr(unsafe.Pointer(&event))); ok == 0 {
			return
		}
	}
	t.hovered = active
	trayUser.NewProc("SetTimer").Call(t.hwnd, widgetFadeTimer, 16, 0)
}
