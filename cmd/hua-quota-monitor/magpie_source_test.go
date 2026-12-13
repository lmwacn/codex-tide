//go:build (darwin && cgo) || windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMagpieQuotaReport(t *testing.T) {
	const raw = `[
 {"provider":"claude","kind":"subscription","user":"other"},
 {"provider":"codex","kind":"plan","user":"key"},
 {"provider":"codex","kind":"subscription","from":"remote","user":"remote"},
 {"provider":"codex","kind":"subscription","plan":"plus","user":"mock@example.invalid","pin":"codex/opaque","alias":"示例",
 "readAt":"2026-02-01T01:02:03Z","lastServedAt":"2026-02-01T01:02:04Z",
 "windows":[{"name":"7 days","used":100},{"name":"5 hours","used":15,"resetsAt":"2026-02-01T04:02:03Z"}],
 "resets":{"count":2,"each":[{"until":"2026-02-03T04:00:00Z","id":"ignored"},{}]}}]`
	accounts, results, err := parseMagpieQuota([]byte(raw))
	if err != nil || len(accounts) != 1 || len(results) != 1 {
		t.Fatalf("账号筛选异常 %v %v", accounts, err)
	}
	p := accounts[0]
	if p.Label != "示例" || p.Name != p.ID || strings.Contains(p.Name, "opaque") || strings.Contains(p.Name, "@") || p.Active || p.Path != "" {
		t.Fatalf("账号映射异常 %+v", p)
	}
	r := results[p.Name]
	if r.Err != nil || r.Cached || r.Observed.Second() != 3 || r.LastServedAt.Second() != 4 || textAt(r.Usage, "plan_type") != "plus" {
		t.Fatalf("额度状态异常 %+v", r)
	}
	if len(r.Windows) != 2 || r.Windows[0].Key != "main:18000" || *r.Windows[0].Used != 15 || r.Windows[0].Reset == nil || r.Windows[1].Key != "main:604800" || *r.Windows[1].Used != 100 {
		t.Fatalf("额度窗口异常 %+v", r.Windows)
	}
	if mapAt(r.Usage, "rate_limit_reset_credits")["available_count"] != float64(2) || nextResetCardExpiry(r.Reset, r.Observed).Day() != 3 {
		t.Fatalf("卡片异常 %+v", r.Reset)
	}
	updated, _, err := parseMagpieQuota([]byte(strings.ReplaceAll(raw, "示例", "改名")))
	if err != nil || updated[0].Name != p.Name {
		t.Fatal("别名不应影响 ID")
	}
}

func TestMagpieQuotaUnavailable(t *testing.T) {
	const raw = `[{"provider":"codex","kind":"subscription","user":"mock","readError":"private","asOf":"2026-02-01T00:00:00Z","windows":[{"name":"5 hours","used":0,"notReadSince":"2026-01-31T00:00:00Z"},{"name":"30 days","used":5}],"resets":{"count":1,"until":"2026-02-02T00:00:00Z"}}]`
	ps, rs, err := parseMagpieQuota([]byte(raw))
	if err != nil || len(ps) != 1 {
		t.Fatal(err)
	}
	r := rs[ps[0].Name]
	if !r.Cached || r.Err == nil || strings.Contains(r.Err.Error(), "private") || len(r.Windows) != 1 || r.Windows[0].Seconds != 30*86400 || nextResetCardExpiry(r.Reset, time.Time{}).Day() != 2 {
		t.Fatalf("缓存窗口错误 %+v", r)
	}
	for _, invalid := range []string{"null", "{}", `[{"provider":"codex","kind":"subscription"}]`, `[{"provider":"codex","kind":"subscription","user":"a"},{"provider":"codex","kind":"subscription","user":"A"}]`} {
		if _, _, err := parseMagpieQuota([]byte(invalid)); err == nil {
			t.Fatal("应拒绝不确定的额度数据")
		}
	}
}

func TestMagpieAutoResetGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	paths := []string{path}
	p := profile{Email: "mock@example.invalid"}
	if checkMagpieReset(p, paths, false) != nil || checkMagpieReset(p, paths, true) == nil {
		t.Fatal("仅在独立使用时允许无喜鹊设置")
	}
	for _, tc := range []struct {
		data  string
		allow bool
	}{
		{`{}`, true}, {`{"codexAutoReset":["other@example.invalid"]}`, true},
		{`{"codexAutoReset":[" MOCK@EXAMPLE.INVALID "]}`, false},
		{`{"codexAutoReset":["mock@example.invalid · Team · abcde"]}`, false}, {`{"codexAutoReset":["unknown"]}`, false}, {`{"codexAutoReset":true}`, false}, {"null", false}, {"bad", false},
	} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if (checkMagpieReset(p, paths, true) == nil) != tc.allow {
			t.Errorf("错误判断 %s", tc.data)
		}
		if tc.data != "{}" && checkMagpieReset(profile{}, paths, true) == nil {
			t.Error("账号不明确时不应自动用卡")
		}
	}
}

func TestMagpieExecutableRejectsSymlink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "fixture")
	if err := os.WriteFile(target, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if validMagpieBinary(dir) || !validMagpieBinary(target) {
		t.Fatal("应只接受常规可执行文件")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if validMagpieBinary(link) {
		t.Fatal("不应接受符号链接")
	}
}
