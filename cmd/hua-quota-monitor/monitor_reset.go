//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type resetSettings struct {
	resetPolicy
	NotifyBefore bool   `json:"notify_before"`
	NotifyAfter  bool   `json:"notify_after"`
	Blocked      string `json:"blocked,omitempty"`
}

func (c *menuController) resetAction(operation, name string) bool {
	switch operation {
	case "reset-history":
		rows, err := readResetHistory(c.store.root)
		if err != nil {
			displayMessage("无法读取使用记录", err.Error())
			return true
		}
		var lines []string
		for _, row := range rows[:min(10, len(rows))] {
			lines = append(lines, fmt.Sprintf("%s  %s · %s\n%s", row.At.Local().Format("01-02 15:04"), row.Label, row.Reason, row.Message))
		}
		if len(lines) == 0 {
			lines = append(lines, "尚无重置卡使用记录。")
		}
		displayMessage("最近使用记录", strings.Join(lines, "\n\n"))
		return true
	case "reset-use":
		c.manualReset(name)
		return true
	case "reset-enable", "reset-mode", "reset-minutes", "reset-threshold", "reset-force", "reset-before", "reset-after":
	default:
		return false
	}
	c.mu.Lock()
	next := c.monitor
	c.mu.Unlock()
	original := next.Reset
	r := &next.Reset
	if next.Source != "local" || (r.Blocked != "" && !(operation == "reset-enable" && r.Enabled)) {
		return true
	}
	switch operation {
	case "reset-enable":
		r.Enabled = !r.Enabled
		if r.Enabled && !confirm("开启自动使用重置卡？", "所有本地账号达到条件后，Tide 会自动使用最先到期的重置卡。使用后无法撤销。") {
			return true
		}
	case "reset-mode":
		r.Mode = name
	case "reset-minutes", "reset-threshold":
		title, value := "到期前多少分钟使用（1–43200）", &r.LeadMinutes
		if operation == "reset-threshold" {
			title, value = "剩余额度不高于多少时使用（0–100%）", &r.Threshold
		}
		answer := ask(title, strconv.Itoa(*value))
		if answer == "" {
			return true
		}
		n, err := strconv.Atoi(answer)
		if err != nil {
			displayMessage("设置未保存", "请输入整数。")
			return true
		}
		*value = n
	case "reset-force":
		r.Force = !r.Force
	case "reset-before":
		r.NotifyBefore = !r.NotifyBefore
	case "reset-after":
		r.NotifyAfter = !r.NotifyAfter
	}
	if err := r.validate(); err != nil {
		displayMessage("设置未保存", err.Error())
		return true
	}
	c.mu.Lock()
	var err error
	switch {
	case c.monitorErr != nil:
		err = c.monitorErr
	case c.monitor.Source != next.Source || c.monitor.Reset != original:
		err = errors.New("设置已发生变化，请重新操作")
	default:
		current := c.monitor
		current.Reset = *r
		err = c.saveMonitorLocked(current)
		if err == nil {
			c.renderLocked()
		}
	}
	c.mu.Unlock()
	if err != nil {
		displayMessage("设置未保存", err.Error())
	}
	return true
}

func (c *menuController) manualReset(name string) {
	c.mu.Lock()
	var p profile
	for _, item := range c.profiles {
		if item.Name == name {
			p = item
			break
		}
	}
	settings := c.monitor.Reset
	card, ok := resetCandidateFor(c.results[name], settings.resetPolicy, true, time.Now())
	ready := c.resetReadyLocked(p, settings)
	c.mu.Unlock()
	if !ok || !ready {
		displayMessage("暂时无法使用重置卡", "请刷新并确认账号和重置卡可用。")
		return
	}
	if err := magpieResetGuard(p); err != nil {
		displayMessage("暂时无法使用重置卡", err.Error())
		return
	}
	detail := "将使用 1 张重置卡，操作无法撤销。"
	if !card.Expires.IsZero() {
		detail = "将使用 1 张 " + card.Expires.Local().Format("2006-01-02 15:04") + " 到期的重置卡，操作无法撤销。"
	}
	if !confirm("为「"+p.Label+"」重置额度？", detail) {
		return
	}
	go func() {
		if c.runReset(p, settings, card, true) {
			c.refresh(true)
		}
	}()
}

func (c *menuController) resetReadyLocked(p profile, s resetSettings) bool {
	if c.monitor.Source != "local" || c.monitor.Reset != s || c.monitorErr != nil || s.Blocked != "" || c.mutating || c.loginCancel != nil || p.ID == "" || p.Path == "" || p.Err != nil {
		return false
	}
	for _, item := range c.profiles {
		if item.Name == p.Name && item.Path == p.Path && item.ID == p.ID && item.Err == nil {
			return true
		}
	}
	return false
}

func (c *menuController) autoReset(profiles []profile, results map[string]quotaResult) {
	c.mu.Lock()
	s := c.monitor.Reset
	local := c.monitor.Source == "local"
	c.mu.Unlock()
	if !local || !s.Enabled || s.Blocked != "" {
		return
	}
	refresh := false
	for _, item := range profiles {
		if card, ok := resetCandidateFor(results[item.Name], s.resetPolicy, false, time.Now()); ok && c.runReset(item, s, card, false) {
			refresh = true
		}
	}
	if refresh {
		c.refresh(true)
	}
}

func (c *menuController) runReset(p profile, s resetSettings, card resetCandidate, manual bool) bool {
	c.mu.Lock()
	if c.resetting || !c.resetReadyLocked(p, s) {
		c.mu.Unlock()
		if manual {
			c.feedback("账号或设置已变化，请稍后重试")
		}
		return false
	}
	c.resetting = true
	c.renderLocked()
	c.mu.Unlock()
	var guardErr error
	allowed := func() bool {
		guardErr = magpieResetGuard(p)
		c.mu.Lock()
		defer c.mu.Unlock()
		return guardErr == nil && c.resetReadyLocked(p, s)
	}
	before := func() {
		if s.NotifyBefore {
			notifyReset("即将使用重置卡", p.Label+" · "+card.Reason)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	row, err := useReset(ctx, c.store.root, c.quota, p, s.resetPolicy, manual, card, allowed, before)
	cancel()
	c.mu.Lock()
	c.resetting = false
	again := c.pendingAll
	c.renderLocked()
	c.mu.Unlock()
	err = errors.Join(err, guardErr)
	message := row.Message
	if err != nil {
		message = err.Error()
		if row.Status == "reset" {
			message = "已使用重置卡，保存记录失败：" + message
		}
	}
	if s.NotifyAfter && (row.Status == "reset" || row.Status == "pending" || row.Status == "failed") {
		notifyReset("重置卡使用结果", p.Label+" · "+message)
	}
	if manual || err != nil {
		c.feedback(p.Label + " · " + message)
	}
	return again || row.Status == "reset" || row.Status == "pending"
}
