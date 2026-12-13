//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowserAuthorizationUsesIsolatedHome(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"loginId":"test","authUrl":"https://auth.openai.com/oauth/authorize?test=1"}}'
printf '%s\n' '{"auth_mode":"chatgpt","tokens":{"access_token":"token","account_id":"test-id"}}' > "$CODEX_HOME/auth.json"
printf '%s\n' '{"method":"account/login/completed","params":{"loginId":"test","success":true}}'
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	unrelated := t.TempDir()
	t.Setenv("CODEX_HOME", unrelated)
	var opened bool
	result, err := isolatedLogin(context.Background(), executable, func(url string) {
		opened = url == "https://auth.openai.com/oauth/authorize?test=1"
	})
	if err != nil || !opened || !strings.Contains(string(result), "test-id") {
		t.Fatalf("网页授权协议验证失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(unrelated, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("授权修改了原 Codex home")
	}
}
