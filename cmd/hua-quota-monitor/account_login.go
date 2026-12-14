//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"os"
	"time"
)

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
