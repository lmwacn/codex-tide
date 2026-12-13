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

// 新授权由喜鹊完成。隔离其首个账号登录时会写入的 Codex 目录，保留喜鹊自己的配置目录。
func syncMagpie(ctx context.Context) error {
	return authorizeMagpie(ctx, magpieBinary(), func(cmd *exec.Cmd) error { return cmd.Run() })
}

func authorizeMagpie(ctx context.Context, bin string, run func(*exec.Cmd) error) (err error) {
	if bin == "" {
		return errors.New("未找到喜鹊，请先安装喜鹊")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	home, err := os.MkdirTemp("", "tide-magpie-")
	if err != nil {
		return errors.New("无法创建喜鹊授权临时目录")
	}
	defer func() {
		if cleanup := os.RemoveAll(home); cleanup != nil {
			err = errors.Join(err, errors.New("未能清理喜鹊授权临时目录"))
		}
	}()
	if !filepath.IsAbs(home) {
		return errors.New("喜鹊授权临时目录必须是绝对路径")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "accounts", "add", "codex")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home)
	configureCodexProcess(cmd)
	output := &magpieSignInNotice{cancel: cancel}
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = 2 * time.Second
	runErr := run(cmd)
	if output.err != nil {
		return output.err
	}
	if runErr == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("喜鹊网页授权超时，请重试")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("喜鹊网页授权未完成，请重试或在喜鹊中添加账号")
}

// 只匹配官方 CLI 需要用户手动交互的提示，授权链接和回调内容都不写日志。
type magpieSignInNotice struct {
	cancel  context.CancelFunc
	err     error
	pending string
}

func (n *magpieSignInNotice) Write(data []byte) (int, error) {
	if n.err == nil {
		s := n.pending + string(data)
		// 管道可能在提示语中间分包，仅保留一小段以识别跨包文本。
		n.pending = strings.Clone(s[max(0, len(s)-64):])
		switch {
		case strings.Contains(s, "Open this link in the browser you sign in with:"):
			n.err = errors.New("喜鹊已设置仅显示登录链接，请在喜鹊中添加账号")
		case strings.Contains(s, "magpie couldn't open the browser:"):
			n.err = errors.New("喜鹊无法打开浏览器，请在喜鹊中添加账号")
		case strings.Contains(s, "where the sign-in comes back"):
			n.err = errors.New("喜鹊无法接收网页回调，请在喜鹊中添加账号")
		}
		if n.err != nil {
			n.cancel()
		}
	}
	return len(data), nil
}
