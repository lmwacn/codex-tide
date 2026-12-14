//go:build (darwin && cgo) || windows

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSwitchAccountMenu(t *testing.T) {
	c := menuController{}
	current := profile{Name: "a", Label: "甲", Path: "auth.json", Active: true, ID: "1"}
	other := profile{Name: "b", Label: "乙", Path: "auth.json", ID: "2"}
	found := false
	for _, entry := range c.monitorActions(other, "a", quotaResult{}) {
		if entry.Title == "切换登录" && entry.Action == "activate:b" {
			found = true
		}
	}
	if !found {
		t.Fatal("非当前账号应提供切换账号")
	}
	for _, entry := range c.monitorActions(current, "a", quotaResult{}) {
		if strings.HasPrefix(entry.Action, "activate:") {
			t.Fatal("当前登录账号不应再提供切换")
		}
	}
}

func TestStandaloneMonitor(t *testing.T) {
	store := newTestStore(t)
	c := menuController{store: store}
	c.loadMonitor()
	if c.monitorErr != nil || c.monitor.Source != "local" || c.monitor.Reset.Enabled {
		t.Fatal("初装必须使用本地、关闭自动用卡")
	}
	if c.monitorAction("login", "") {
		t.Fatal("登录不是监控设置")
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
		t.Fatal("不应再保存喜鹊来源")
	}
	path := filepath.Join(store.root, "monitor.json")
	if err := writePrivate(path, []byte(`{"source":"magpie","reset":{"mode":"expiry","minutes":120,"threshold":10}}`)); err != nil {
		t.Fatal(err)
	}
	restored := menuController{store: store}
	restored.loadMonitor()
	saved, err := readRegular(path)
	if err != nil || restored.monitor.Source != "local" || restored.monitorErr != nil || restored.monitor.Reset.Enabled || strings.Contains(string(saved), "magpie") {
		t.Fatal("旧的喜鹊来源应回到本地账号")
	}
	if err := writePrivate(path, []byte(`{"source":"local","reset":{"enabled":true}}`)); err != nil {
		t.Fatal(err)
	}
	restored.loadMonitor()
	if restored.monitorErr == nil || restored.monitor.Reset.Enabled || restored.saveMonitorLocked(next) == nil {
		t.Fatal("配置损坏不应允许用卡或覆盖设置")
	}
}
