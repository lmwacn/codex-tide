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
	Pin    string            `json:"magpie_pin,omitempty"`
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
	if err != nil || json.Unmarshal(data, &next) != nil || next.validate() != nil {
		c.monitor = monitorSettings{}
		c.monitorErr = errors.New("监控设置无效，已暂停查询。请修复或移走 " + filepath.Join(c.store.root, "monitor.json") + " 后重新启动 Tide")
		return
	}
	c.monitor = next
}

func (s monitorSettings) validate() error {
	if s.Source != "local" && s.Source != "magpie" {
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
	if !item.Active && item.Err == nil && (item.SwitchUser != "" || (!item.Magpie && !errors.Is(result.Err, errLoginExpired))) {
		notes = append(notes, action("切换登录…", "switch-login:"+item.Name))
	}
	if item.identity() != "" {
		notes = append(notes, action("设置备注…", "note:"+item.Name))
		if c.monitor.note(item) != "" {
			notes = append(notes, action("清除备注", "clear-note:"+item.Name))
		}
	}
	if item.Magpie {
		actions := []menuEntry{action("打开喜鹊", "open-magpie")}
		if item.Name != main {
			actions = append(actions, action("设为顶栏主账号", "select:"+item.Name))
		}
		return append(notes, actions...)
	}
	actions := append(notes, accountActions(item, main)...)
	if _, ok := resetCandidateFor(result, defaultResetPolicy(), true, time.Now()); ok {
		actions = append(actions, divider(), action("使用重置卡…", "reset-use:"+item.Name))
	}
	return actions
}

func (c *menuController) monitorAction(op, arg string) bool {
	if op == "open-magpie" {
		if err := openMagpie(); err != nil {
			displayMessage("无法打开喜鹊", err.Error())
		}
		return true
	}
	c.mu.Lock()
	magpie := c.monitor.Source == "magpie"
	switch op {
	case "magpie-add":
		c.mu.Unlock()
		return !magpie
	case "source", "reorder", "select":
	case "rename", "delete", "reveal", "reauthorize":
		for _, p := range c.profiles {
			if p.Name == arg && p.Magpie {
				c.mu.Unlock()
				return true
			}
		}
		c.mu.Unlock()
		return false
	default:
		c.mu.Unlock()
		return false
	}
	err := c.updateMonitorLocked(op, arg)
	c.mu.Unlock()
	if err != nil {
		displayMessage("设置未保存", err.Error())
	} else if op == "source" {
		c.refresh(true)
	}
	return true
}

func (c *menuController) updateMonitorLocked(op, arg string) error {
	if c.resetting || c.mutating || c.loginCancel != nil {
		return errors.New("请等待当前账号操作完成")
	}
	next := c.monitor
	switch op {
	case "source":
		if arg == next.Source {
			return nil
		}
		if arg == "magpie" && !magpieInstalled() {
			return errors.New("未检测到喜鹊，请先安装喜鹊")
		}
		next.Source = arg

	case "select":
		if !containsProfile(c.profiles, arg) {
			return errors.New("未找到该账号")
		}
		next.Pin = arg
		for _, p := range c.profiles {
			if p.Name == arg && !p.Magpie {
				if err := c.store.change(arg, "select", "", nil); err != nil {
					return err
				}
				next.Pin = ""
			}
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
	if err := c.saveMonitorLocked(next); err != nil {
		return err
	}
	if op == "source" {
		c.generation++
		if next.Source == "local" {
			var local []profile
			for _, p := range c.profiles {
				if !p.Magpie {
					p.Linked = ""
					p.SwitchUser = ""
					local = append(local, p)
				} else {
					delete(c.results, p.Name)
				}
			}
			c.profiles = local
		}
		c.refreshError = nil
	} else if op == "select" {
		for i := range c.profiles {
			c.profiles[i].Selected = c.profiles[i].Name == arg
		}
	}
	c.renderLocked()
	return nil
}

// 趋势页复用同一次喜鹊查询，避免触发本地账号查询或额外授权。
type quotaSnapshot func() ([]profile, map[string]quotaResult, bool)

func (c *menuController) sharedQuota() ([]profile, map[string]quotaResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.monitor.Source != "magpie" {
		return nil, nil, false
	}
	rows := make(map[string]quotaResult, len(c.results))
	for name, r := range c.results {
		rows[name] = r
	}
	return append([]profile(nil), c.profiles...), rows, true
}
