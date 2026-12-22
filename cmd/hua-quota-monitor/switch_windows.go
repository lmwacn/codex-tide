package main

import (
	"errors"
	"fmt"
)

func (c *menuController) activate(name string) error {
	return c.switchWindowsAccount(name, windowsCodexRunning, confirm)
}

func (c *menuController) switchWindowsAccount(name string, running func() (bool, error), proceed func(string, string) bool) error {
	check := func() (bool, error) {
		busy, err := running()
		if err != nil {
			return false, fmt.Errorf("无法确认 Codex 是否已退出，已取消切换：%w", err)
		}
		return busy, nil
	}
	busy, err := check()
	if err != nil {
		return err
	}
	if busy {
		if !proceed("请先正常退出 Codex", "请等任务完成，退出 Codex、ChatGPT 和相关 CLI 会话，再点「确定」继续切换。") {
			return nil
		}
		if busy, err = check(); err != nil {
			return err
		} else if busy {
			return errors.New("仍检测到 Codex 或 ChatGPT 进程。请完全退出后重试")
		}
	}
	if c.services.watch {
		if _, err := c.services.request("sync"); err != nil {
			return err
		}
		if busy, err = check(); err != nil {
			return err
		} else if busy {
			return errors.New("同步期间 Codex 或 ChatGPT 已启动，已取消切换")
		}
	}
	return c.store.change(name, "activate", "", nil)
}

func (c *menuController) switchMessage() string {
	if c.services.watch {
		return "退出 Codex 后同步项目并切换，再打开客户端。"
	}
	return "退出 Codex 后切换，下次启动生效。"
}
