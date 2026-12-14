//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type monitorSettings struct {
	Notes  map[string]string `json:"notes,omitempty"`
	Source string            `json:"source"`
	Order  []string          `json:"display_order,omitempty"`
	Reset  resetSettings     `json:"reset"`
}

func (c *menuController) loadMonitor() {
	c.monitorErr = nil
	c.monitor = monitorSettings{Source: "local", Reset: resetSettings{resetPolicy: defaultResetPolicy(), NotifyAfter: true}}
	data, err := readRegular(filepath.Join(c.store.root, "monitor.json"))
	if errors.Is(err, os.ErrNotExist) {
		// 旧配置中只沿用显示顺序。
		var legacy struct {
			Order []string `json:"display_order"`
		}
		raw, e := readRegular(filepath.Join(c.store.root, "gateway.json"))
		if e == nil && json.Unmarshal(raw, &legacy) == nil {
			c.monitor.Order = legacy.Order
		}
		return
	}
	var next monitorSettings
	if err != nil || json.Unmarshal(data, &next) != nil {
		c.monitor = monitorSettings{}
		c.monitorErr = errors.New("监控设置无效，已暂停查询。请修复或移走 " + filepath.Join(c.store.root, "monitor.json") + " 后重新启动 Tide")
		return
	}
	// 旧版可以把喜鹊当作账号来源。该来源已移除，改回本地账号并写回配置。
	migrated := next.Source == "magpie"
	if migrated {
		next.Source = "local"
	}
	if next.validate() != nil {
		c.monitor = monitorSettings{}
		c.monitorErr = errors.New("监控设置无效，已暂停查询。请修复或移走 " + filepath.Join(c.store.root, "monitor.json") + " 后重新启动 Tide")
		return
	}
	c.monitor = next
	if migrated {
		_ = c.saveMonitorLocked(next)
	}
}

func (s monitorSettings) validate() error {
	if s.Source != "local" {
		return errors.New("监控来源与用卡设置不兼容")
	}
	return s.Reset.validate()
}

func (c *menuController) saveMonitorLocked(next monitorSettings) error {
	if c.monitorErr != nil {
		return c.monitorErr
	}
	if err := next.validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err = writePrivate(filepath.Join(c.store.root, "monitor.json"), raw); err == nil {
		c.monitor = next
	}
	return err
}

func (c *menuController) monitorActions(item profile, main string, result quotaResult) []menuEntry {
	var notes []menuEntry
	if !item.Active && item.Err == nil && item.Path != "" && !errors.Is(result.Err, errLoginExpired) {
		notes = append(notes, action("切换登录", "activate:"+item.Name))
	}
	if item.identity() != "" {
		notes = append(notes, action("设置备注…", "note:"+item.Name))
		if c.monitor.note(item) != "" {
			notes = append(notes, action("清除备注", "clear-note:"+item.Name))
		}
	}
	actions := append(notes, accountActions(item, main)...)
	if _, ok := resetCandidateFor(result, defaultResetPolicy(), true, time.Now()); ok {
		actions = append(actions, divider(), action("使用重置卡…", "reset-use:"+item.Name))
	}
	return actions
}

func (c *menuController) monitorAction(op, arg string) bool {
	c.mu.Lock()
	switch op {
	case "reorder", "select":
	default:
		c.mu.Unlock()
		return false
	}
	err := c.updateMonitorLocked(op, arg)
	c.mu.Unlock()
	if err != nil {
		displayMessage("设置未保存", err.Error())
	}
	return true
}

func (c *menuController) updateMonitorLocked(op, arg string) error {
	if c.resetting || c.mutating || c.loginCancel != nil {
		return errors.New("请等待当前账号操作完成")
	}
	next := c.monitor
	switch op {
	case "select":
		if !containsProfile(c.profiles, arg) {
			return errors.New("未找到该账号")
		}
		if err := c.store.change(arg, "select", "", nil); err != nil {
			return err
		}
	case "reorder":
		var names []string
		if json.Unmarshal([]byte(arg), &names) != nil || len(names) != len(c.profiles) {
			return errors.New("账号列表已变化，请重试")
		}
		seen := map[string]bool{}
		for _, name := range names {
			if seen[name] || !containsProfile(c.profiles, name) {
				return errors.New("账号顺序无效")
			}
			seen[name] = true
		}
		next.Order = names
	default:
		return errors.New("未知设置")
	}
	if op == "reorder" {
		if err := c.saveMonitorLocked(next); err != nil {
			return err
		}
	} else {
		for i := range c.profiles {
			c.profiles[i].Selected = c.profiles[i].Name == arg
		}
	}
	c.renderLocked()
	return nil
}
