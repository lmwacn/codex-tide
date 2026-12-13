//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (c *menuController) switchLogin(p profile) {
	if p.Name == "" || p.Active {
		return
	}
	viaMagpie := p.SwitchUser != ""
	detail := "请在 Codex 登录页选择对应账号。已打开的桌面端可能需要重新打开。"
	if viaMagpie {
		detail = "将通过喜鹊切换 Codex 登录。已打开的桌面端可能需要重新打开。"
	}
	if !confirm("切换到「"+p.Label+"」？", detail) {
		return
	}
	c.mu.Lock()
	if c.loginCancel != nil || c.mutating || c.resetting || !containsProfile(c.profiles, p.Name) {
		c.mu.Unlock()
		c.feedback("请等待当前操作完成后重试")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	done := make(chan struct{})
	c.loginCancel, c.loginDone = cancel, done
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		defer cancel()
		err := c.store.requestLogin(ctx, p)
		c.mu.Lock()
		c.loginCancel, c.loginDone = nil, nil
		close(done)
		c.renderLocked()
		c.mu.Unlock()
		if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			displayMessage("切换未确认", err.Error())
		}
		c.refresh(true)
	}()
}

func (s accountStore) requestLogin(ctx context.Context, p profile) error {
	var cmd *exec.Cmd
	if p.SwitchUser != "" {
		bin := magpieBinary()
		if bin == "" || strings.HasPrefix(p.SwitchUser, "-") || strings.EqualFold(p.SwitchUser, "next") || !strings.Contains(p.SwitchUser, "@") {
			return errors.New("无法确认喜鹊账号，请刷新列表")
		}
		cmd = exec.CommandContext(ctx, bin, "accounts", "switch", "codex", p.SwitchUser)
	} else {
		if p.Magpie {
			return errors.New("喜鹊账号离线，请刷新后重试")
		}
		cli, err := findCLI()
		if err != nil {
			return err
		}
		cmd = exec.CommandContext(ctx, cli, "login")
	}
	if filepath.Base(s.canonical) != "auth.json" {
		return errors.New("自定义登录文件无法通过 Codex 登录更新")
	}
	cmd.Env = append(os.Environ(), "CODEX_HOME="+filepath.Dir(s.canonical))
	configureCodexProcess(cmd)
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return errors.New("登录命令未完成，请检查登录状态后重试")
	}
	if p.Magpie {
		rows, _, err := fetchMagpie(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Name == p.Name && row.Active {
				return nil
			}
		}
		return errors.New("喜鹊尚未确认目标账号已登录，请刷新列表")
	}
	rows, err := s.profiles(false)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Active && row.Name == p.Name && row.identity() == p.identity() {
			return nil
		}
	}
	return errors.New("当前登录与目标账号不一致，请核对 Codex 登录账号")
}

// 只检查登录文件元数据。没有变化时不额外查询额度。
func (c *menuController) watchLogin() {
	last, _ := os.Stat(c.store.canonical)
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for range timer.C {
		current, err := os.Stat(c.store.canonical)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if !loginChanged(last, current) {
			continue
		}
		last = current
		c.refreshLoginMark()
		c.refresh(true)
	}
}
func loginChanged(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a != nil || b != nil
	}
	return !os.SameFile(a, b) || a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime())
}

// 切换标记不等待额度网络请求，避免旧请求完成时把选中状态改回去。
func (c *menuController) refreshLoginMark() {
	rows, err := c.store.profiles(false)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.applyLoginMark(rows)
	c.renderLocked()
}

func (c *menuController) applyLoginMark(rows []profile) {
	active := ""
	for _, p := range rows {
		if p.Active {
			active = p.Name
			break
		}
	}
	for i, p := range c.profiles {
		c.profiles[i].Active = active != "" && p.Name == active
	}
}
