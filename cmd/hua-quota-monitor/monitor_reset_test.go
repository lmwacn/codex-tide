//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestMonitorResetReadiness(t *testing.T) {
	item := profile{ID: "acc", Name: "alias", Label: "显示名称", Path: "fake-account.json"}
	s := resetSettings{resetPolicy: defaultResetPolicy()}
	s.Enabled = true
	c := &menuController{profiles: []profile{item}}
	c.monitor.Source = "local"
	c.monitor.Reset = s
	if !c.resetReadyLocked(item, s) {
		t.Fatal("本地账号应允许复核")
	}
	for _, tc := range []struct {
		name   string
		change func()
	}{
		{"登录账号已变化", func() { c.profiles[0].ID = "different" }},
		{"配置已变化", func() { c.monitor.Reset.Enabled = false }},
		{"喜鹊模式", func() { c.monitor.Source = "magpie" }},
		{"配置损坏", func() { c.monitorErr = errors.New("无法读取") }},
		{"账号操作中", func() { c.mutating = true }},
		{"授权中", func() { c.loginCancel = func() {} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c = &menuController{profiles: []profile{item}}
			c.monitor.Source = "local"
			c.monitor.Reset = s
			tc.change()
			if c.resetReadyLocked(item, s) {
				t.Error("未阻止提交")
			}
		})
	}
}

func TestMonitorResetSettingsJSON(t *testing.T) {
	var r resetSettings
	if err := json.Unmarshal([]byte(`{"mode":"quota","threshold":4,"minutes":18,"enabled":true,"notify_before":true,"notify_after":true}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.Mode != "quota" || r.Threshold != 4 || r.LeadMinutes != 18 || !r.Enabled || !r.NotifyAfter || !r.NotifyBefore {
		t.Fatal("未读取重置卡设置", r)
	}
	var model map[string]any
	data, err := json.Marshal(r)
	if err != nil || json.Unmarshal(data, &model) != nil || model["minutes"] != float64(18) || model["blocked"] != nil {
		t.Fatal("界面模型不匹配", string(data), err)
	}
}
