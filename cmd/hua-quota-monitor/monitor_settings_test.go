//go:build (darwin && cgo) || windows

package main

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestStandaloneMonitor(t *testing.T) {
	store := newTestStore(t)
	c := menuController{store: store}
	c.loadMonitor()
	if c.monitorErr != nil || c.monitor.Source != "local" || c.monitor.Reset.Enabled {
		t.Fatal("初装必须使用本地、关闭自动用卡")
	}
	if !c.monitorAction("magpie-add", "") || c.monitorAction("login", "") {
		t.Fatal("独立模式操作错误")
	}
	if err := c.updateMonitorLocked("reorder", `["a","a"]`); err == nil {
		t.Fatal("错误的顺序生效")
	}
	next := c.monitor
	next.Reset.Enabled = true
	if err := c.saveMonitorLocked(next); err != nil {
		t.Fatal(err)
	}
	next.Source = "magpie"
	if err := c.saveMonitorLocked(next); err == nil {
		t.Fatal("共享模式仍然自动用卡")
	}
	next.Reset.Enabled = false
	if err := c.saveMonitorLocked(next); err != nil {
		t.Fatal(err)
	}
	restored := menuController{store: store}
	restored.loadMonitor()
	if restored.monitor.Source != "magpie" || restored.monitorErr != nil || !restored.monitorAction("login", "") || restored.monitorAction("magpie-add", "") {
		t.Fatal("喜鹊来源未恢复或仍允许本地授权")
	}
	path := filepath.Join(store.root, "monitor.json")
	if err := writePrivate(path, []byte(`{"source":"local","reset":{"enabled":true}}`)); err != nil {
		t.Fatal(err)
	}
	restored.loadMonitor()
	if restored.monitorErr == nil || restored.monitor.Reset.Enabled || restored.saveMonitorLocked(next) == nil {
		t.Fatal("配置损坏不应允许用卡或覆盖设置")
	}
}

func TestSharedSourceDashboard(t *testing.T) {
	store := newTestStore(t)
	if err := store.add("personal", "仅本地", testAuth("local", "fake")); err != nil {
		t.Fatal(err)
	}
	profiles, results, err := parseMagpieQuota([]byte(`[{"provider":"codex","kind":"subscription","user":"demo@example.invalid","alias":"共享示例","windows":[{"name":"5 hours","used":20}]}]`))
	if err != nil || len(profiles) != 1 {
		t.Fatal(err)
	}
	c := menuController{store: store, profiles: profiles, results: results}
	c.monitor.Source = "magpie"
	for _, a := range c.panelModelLocked(profiles[0].Name, nil, nil).Accounts[0].Actions {
		if a.Action != "open-magpie" {
			t.Fatal("共享来源出现本地操作", a.Action)
		}
	}
	services := menuServices{store: store.root, auth: store.canonical, shared: c.sharedQuota}
	db := quotaDatabase(filepath.Join(store.root, "usage-history.sqlite3"))
	if err := db.initialize(); err != nil {
		t.Fatal(err)
	}
	url, err := services.dashboard()
	if err != nil {
		t.Fatal(err)
	}
	defer services.dash.server.Close()
	get := func(path string) string {
		r, e := http.Get(url + path)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		data, e := io.ReadAll(r.Body)
		if e != nil || r.StatusCode != 200 {
			t.Fatal(path, e, r.StatusCode)
		}
		return string(data)
	}
	if body := get("api/accounts"); !strings.Contains(body, "共享示例") || strings.Contains(body, "仅本地") {
		t.Fatal(body)
	}
	if body := get("api/codex"); !strings.Contains(body, "used_percent") {
		t.Fatal(body)
	}
	c.mu.Lock()
	c.monitor.Source = "local"
	c.mu.Unlock()
	if body := get("api/accounts"); strings.Contains(body, "共享示例") || !strings.Contains(body, "仅本地") {
		t.Fatal(body)
	}
}
