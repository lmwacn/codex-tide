//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeLoginSeparateFromRoutePool(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if id := r.Header.Get("ChatGPT-Account-Id"); id != "beta" {
			t.Errorf("实际请求账号 %q", id)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"status\":\"completed\"}}\n\n")
	})
	original, err := os.ReadFile(g.nativeAuthFile)
	if err != nil {
		t.Fatal(err)
	}
	dest := g.accounts()[1].profile
	dest.Name, dest.Label = "beta", "乙"
	used := float64(20)
	c := menuController{profiles: []profile{{ID: "fake-tide", Name: "login", Label: "甲", Active: true}, dest}, results: map[string]quotaResult{}}
	for _, p := range c.profiles {
		c.results[p.Name] = quotaResult{Usage: object{}, Windows: []quotaWindow{{Key: "main:604800", Used: &used}}}
	}
	c.gateway.settings.Accounts = []string{"beta"}
	g.accounts = c.gatewayAccounts
	var row routeEntry
	g.publish = func(e routeEntry) { row = e }
	send := func() int {
		return nativeCall(g, "POST", "/responses", strings.NewReader(`{"model":"test","input":"ok"}`), nil).Code
	}
	for range 2 {
		if code := send(); code != 200 || strings.Join(row.Accounts, ",") != "乙 (200)" {
			t.Fatalf("转发 %d %+v", code, row)
		}
	}
	c.gateway.settings.Accounts = nil
	if code := send(); code < 400 || calls.Load() != 2 {
		t.Fatalf("空账号池 %d, 转发次数 %d", code, calls.Load())
	}
	if login := c.panelModelLocked("login", nil, nil).Active; login != "甲" {
		t.Fatalf("当前登录 %q", login)
	}
	if b, err := os.ReadFile(g.nativeAuthFile); err != nil || !bytes.Equal(b, original) {
		t.Fatalf("登录文件发生变化或读取失败 %v", err)
	}
}

func TestNewAccountRoutingPreference(t *testing.T) {
	c := &menuController{store: newTestStore(t)}
	add := func(id string) {
		t.Helper()
		if err := c.add(id, testAuth(id, "fixture")); err != nil {
			t.Fatal(err)
		}
	}
	add("first")
	add("second")
	if got := strings.Join(c.gateway.settings.Accounts, ","); got != "first,second" || c.gateway.settings.Enabled {
		t.Fatalf("新增账号 %s", got)
	}
	if err := c.gatewayAction("gateway-account", profile{ID: "first"}, ""); err != nil {
		t.Fatal(err)
	}
	restored := menuController{store: c.store}
	restored.loadGateway()
	ps, err := c.store.profiles(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == "first" {
			if err := c.store.change(p.Name, "delete", "", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	c = &restored
	add("first")
	if got := strings.Join(c.gateway.settings.Accounts, ","); got != "second" {
		t.Fatalf("手动关闭后重新加入了 %s", got)
	}
}

func TestOldDisabledAccountReimport(t *testing.T) {
	c := menuController{store: newTestStore(t)}
	if err := c.store.add("old", "旧账号", testAuth("old-id", "fixture")); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(c.gatewayFile("gateway.json"), []byte(`{"accounts":["other"]}`)); err != nil {
		t.Fatal(err)
	}
	c.loadGateway()
	if err := c.store.change("old", "delete", "", nil); err != nil {
		t.Fatal(err)
	}
	restored := menuController{store: c.store}
	restored.loadGateway()
	if err := restored.add("重新导入", testAuth("old-id", "fixture")); err != nil {
		t.Fatal(err)
	}
	if strings.Join(restored.gateway.settings.Accounts, ",") != "other" {
		t.Fatal("旧账号被重新勾选")
	}
}
