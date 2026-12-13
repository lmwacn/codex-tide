//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestMagpieAuthorizeIsolated(t *testing.T) {
	actual := t.TempDir()
	t.Setenv("CODEX_HOME", actual)
	var dir string
	err := authorizeMagpie(context.Background(), "mock", func(cmd *exec.Cmd) error {
		dir = cmd.Dir
		if dir == "" || dir == actual || !reflect.DeepEqual(cmd.Args, []string{"mock", "accounts", "add", "codex"}) {
			t.Fatal("非独立授权")
		}
		if cmd.Env[len(cmd.Env)-1] != "CODEX_HOME="+dir || cmd.Stdin != nil {
			t.Fatal("不应传入已有登录信息")
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatal("未创建独立目录")
		}
		return nil
	})
	if err != nil || dir == "" || os.Getenv("CODEX_HOME") != actual {
		t.Fatal("授权应保留原环境", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("授权临时目录未清理")
	}
}

func TestMagpieAuthorizeErrors(t *testing.T) {
	for _, hint := range []string{"Open this link in the browser you sign in with:", "magpie couldn't open the browser:", "Another program has port 1455, where the sign-in comes back", "unknown"} {
		var dir string
		err := authorizeMagpie(context.Background(), "mock", func(cmd *exec.Cmd) error {
			dir = cmd.Dir
			for _, part := range []string{hint[:4], hint[4:] + " private"} {
				if _, err := io.WriteString(cmd.Stdout, part); err != nil {
					t.Fatal(err)
				}
			}
			return errors.New("private")
		})
		if err == nil || strings.Contains(err.Error(), "private") || (hint != "unknown" && !strings.Contains(err.Error(), "请在喜鹊中添加账号")) {
			t.Fatal("错误处理异常", err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("失败后临时目录未清理")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(authorizeMagpie(ctx, "mock", nil), context.Canceled) || authorizeMagpie(context.Background(), "", nil) == nil {
		t.Fatal("取消或未安装时不应启动命令")
	}
}
