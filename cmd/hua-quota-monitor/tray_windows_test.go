package main

import (
	"encoding/json"
	"syscall"
	"testing"
	"unsafe"

	"github.com/lmwacn/codex-tide/assets"
)

func TestWindowsTrayIcon(t *testing.T) {
	// Shell_NotifyIconW 要求 CBSize 与当前架构的 NOTIFYICONDATAW 布局一致。
	expected := uintptr(976)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		expected = 956
	}
	if n := unsafe.Sizeof(trayIconData{}); n != expected {
		t.Fatalf("NOTIFYICONDATAW 长度 %d，应为 %d", n, expected)
	}
	for _, data := range [][]byte{assets.AppIcon, assets.MenubarIcon} {
		icon := trayLoadIcon(data, 32)
		if icon == 0 {
			t.Fatal("无法从内嵌 PNG 加载图标")
		}
		trayUser.NewProc("DestroyIcon").Call(icon)
	}
}

func TestWindowsWidgetLegacyPreferences(t *testing.T) {
	var prefs widgetPreferences
	if err := json.Unmarshal([]byte(`{"x":-580,"y":221,"locked":false,"appearance":"translucent"}`), &prefs); err != nil {
		t.Fatal(err)
	}
	prefs.normalize()
	if prefs.Style != "capsule" || prefs.X != -580 || prefs.Y != 221 || prefs.Hidden || prefs.Locked || prefs.Appearance != "translucent" {
		t.Fatal(prefs)
	}
}

func TestWindowsTrayRefreshClearsActions(t *testing.T) {
	old := trayLast.Load()
	defer trayLast.Store(old)
	widget := widgetWindow{}
	for _, data := range []string{`{"title":"","items":[{"title":"删除","action":"delete:first","checked":true}]}`, `{"title":"","items":[{"title":"正在刷新"}]}`} {
		trayLast.Store(&data)
		widget.refresh()
	}
	if len(widget.model.Items) != 1 || widget.model.Items[0].Action != "" || widget.model.Items[0].Checked {
		t.Fatalf("上一帧的操作未清除：%+v", widget.model.Items)
	}
}

func TestTrayNotificationText(t *testing.T) {
	var buf [5]uint16
	copyTrayMessage(buf[:], "abc🌊")
	if got := syscall.UTF16ToString(buf[:]); got != "abc" {
		t.Fatalf("截断错误 %q", got)
	}
	copyTrayMessage(buf[:], "甲\x00乙")
	if got := syscall.UTF16ToString(buf[:]); got != "甲�乙" {
		t.Fatalf("通知文本错误 %q", got)
	}
}

func TestWidgetPlacement(t *testing.T) {
	work := trayRect{-1920, -120, 0, 960}
	for _, test := range []struct {
		start trayRect
		want  trayPoint
	}{
		{trayRect{-1870, 480, -1818, 532}, trayPoint{-1912, 480}},
		{trayRect{-107, 480, -55, 532}, trayPoint{-60, 480}},
		{trayRect{-900, -65, -848, -13}, trayPoint{-900, -112}},
		{trayRect{-900, 840, -848, 892}, trayPoint{-900, 900}},
	} {
		got := snapWidget(test.start, work, 8)
		if got != test.want {
			t.Errorf("吸附得到 %v，期望 %v", got, test.want)
		}
		ball := trayRect{got.X, got.Y, got.X + 52, got.Y + 52}
		p := panelOrigin(ball, work, 360, 580, 10)
		if p.X < work.Left || p.Y < work.Top || p.X+360 > work.Right || p.Y+580 > work.Bottom {
			t.Errorf("面板越界 %v", p)
		}
		if p.X < ball.Right && p.X+360 > ball.Left && p.Y < ball.Bottom && p.Y+580 > ball.Top {
			t.Errorf("面板遮盖悬浮球 %v %v", ball, p)
		}
	}
}
func TestWidgetRing(t *testing.T) {
	if (trayModel{}).percent() != "—" {
		t.Fatal("缺失额度不应显示为零")
	}
	for _, i := range []int{0, 1, 10, 11, 25, 26, 50, 100} {
		model := trayModel{Remaining: &i, Title: "99% · 100 点"}
		if i == 0 && model.percent() != "0%" {
			t.Fatal("百分比不能由托盘提示推断")
		}
		size := 52
		pixels := ringPixels(size, i)
		if pixels[size*26+26] != 0xffffff {
			t.Fatal("圆心应为白色")
		}
		if i == 0 && pixels[size*26+47] != 0xe6e9ee {
			t.Fatal("空环误显示进度")
		}
		if i == 50 && (pixels[size*26+47] != ringColor(i) || pixels[size*26+4] != 0xe6e9ee) {
			t.Fatal("进度应从顶部顺时针开始")
		}
		if i == 100 && pixels[size*26+4] != ringColor(i) {
			t.Fatal("满环不完整")
		}
	}
	if ringColor(10) == ringColor(11) || ringColor(25) == ringColor(26) {
		t.Fatal("颜色阈值错误")
	}
}
