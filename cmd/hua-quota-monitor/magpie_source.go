//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// 同步和查询都只使用标准安装目录，不从 PATH 寻找同名程序。
func magpieBinary() string {
	var paths []string
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(base) && filepath.VolumeName(base) != "" && !strings.HasPrefix(base, `\\`) {
			paths = append(paths, filepath.Join(base, "Programs", "magpie", "magpie.exe"))
		}
	} else {
		const bundle = "magpie.app/Contents/MacOS/magpie"
		paths = append(paths, filepath.Join("/Applications", bundle))
		if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
			paths = append(paths, filepath.Join(home, "Applications", bundle))
		}
	}
	for _, path := range paths {
		if validMagpieBinary(path) {
			return path
		}
	}
	return ""
}

func validMagpieBinary(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(path) || (real != path && !(runtime.GOOS == "windows" && strings.EqualFold(real, path))) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0)
}

func magpieInstalled() bool { return magpieBinary() != "" }

func openMagpie() error {
	bin := magpieBinary()
	if bin == "" {
		return errors.New("未找到喜鹊，请先安装喜鹊")
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", filepath.Dir(filepath.Dir(filepath.Dir(bin)))).Run()
	}
	cmd := exec.Command(bin)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func fetchMagpie(ctx context.Context) ([]profile, map[string]quotaResult, error) {
	bin := magpieBinary()
	if bin == "" {
		return nil, nil, errors.New("未找到喜鹊，请先安装喜鹊")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "accounts", "codex", "--json")
	configureCodexProcess(cmd)
	raw, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, errors.New("喜鹊额度查询失败，请检查喜鹊是否正常运行")
	}
	return parseMagpieQuota(raw)
}

type magpieCard struct {
	Agent, Lapsed                                                  string
	Active                                                         bool
	Provider, Kind, User, Alias, Pin, Plan, From, Error, ReadError string
	ReadAt, AsOf, LastServedAt                                     time.Time
	ReadDeferred                                                   bool
	Windows                                                        []struct {
		Name, Lane             string
		Used                   *float64
		ResetsAt, NotReadSince time.Time
		Text, Unlimited        bool
	}
	Resets *struct {
		Count int
		Until time.Time
		Each  []struct{ Until time.Time }
	}
}

func parseMagpieQuota(raw []byte) ([]profile, map[string]quotaResult, error) {
	var cards []magpieCard
	if json.Unmarshal(raw, &cards) != nil || cards == nil {
		return nil, nil, errors.New("喜鹊额度格式无效")
	}
	var accounts []profile
	results := make(map[string]quotaResult)
	for _, card := range cards {
		if card.Agent == "codex" {
			card.Provider = "codex"
			card.Kind = "subscription"
		}
		if card.Provider != "codex" || card.Kind != "subscription" || card.From != "" {
			continue
		}
		identity := strings.TrimSpace(card.Pin)
		if identity == "" {
			identity = strings.ToLower(strings.TrimSpace(card.User))
		}
		if identity == "" {
			return nil, nil, errors.New("喜鹊账号缺少身份标识")
		}
		hash := sha256.Sum256([]byte(identity))
		name := fmt.Sprintf("magpie-%x", hash[:16])
		if _, exists := results[name]; exists {
			return nil, nil, errors.New("喜鹊返回了重复的账号标识")
		}
		label := strings.TrimSpace(card.Alias)
		if label == "" {
			label = strings.TrimSpace(card.User)
		}
		if label == "" {
			label = "Codex " + name[7:13]
		}
		p := profile{Name: name, ID: name, Label: label, Magpie: true, MailKey: mailKey(card.User), Active: card.Active}
		if strings.Contains(card.User, "@") && card.Lapsed == "" {
			p.SwitchUser = strings.TrimSpace(card.User)
		}
		accounts = append(accounts, p)
		results[name] = card.result()
	}
	return accounts, results, nil
}

func (c magpieCard) result() quotaResult {
	result := quotaResult{Observed: c.ReadAt, LastServedAt: c.LastServedAt, Cached: !c.AsOf.IsZero() || c.ReadDeferred || c.ReadError != ""}
	if result.Observed.IsZero() {
		result.Observed = c.AsOf
	}
	if result.Observed.IsZero() && !result.Cached {
		result.Observed = time.Now()
	}
	if c.Error != "" || c.ReadError != "" {
		result.Err = errors.New("喜鹊未能刷新此账号的额度")
	}
	limit := object{}
	for _, w := range c.Windows {
		if w.Text || w.Unlimited || w.Lane != "" || !w.NotReadSince.IsZero() || w.Used == nil || *w.Used < 0 || *w.Used > 100 {
			continue
		}
		seconds := magpieWindowSeconds(w.Name)
		if seconds == 0 && w.Name != "Allowance" && w.Name != "Spending limit" {
			continue
		}
		entry := object{"limit_window_seconds": float64(seconds), "used_percent": *w.Used}
		if !w.ResetsAt.IsZero() {
			entry["reset_at"] = float64(w.ResetsAt.Unix())
		}
		if len(limit) == 0 {
			limit["primary_window"] = entry
		} else {
			limit["secondary_window"] = entry
			break
		}
	}
	if len(limit) == 0 && c.Resets == nil {
		if result.Err == nil {
			result.Err = errors.New("喜鹊暂无可用的额度读数")
		}
		return result
	}
	result.Usage = object{"plan_type": c.Plan, "rate_limit": limit}
	result.Windows = quotaWindows(result.Usage)
	if cards := c.Resets; cards != nil {
		result.Usage["rate_limit_reset_credits"] = object{"available_count": float64(cards.Count)}
		var credits []any
		for _, card := range cards.Each {
			if !card.Until.IsZero() {
				credits = append(credits, object{"expires_at": card.Until.Format(time.RFC3339Nano)})
			}
		}
		if len(credits) == 0 && !cards.Until.IsZero() {
			credits = append(credits, object{"expires_at": cards.Until.Format(time.RFC3339Nano)})
		}
		if len(credits) > 0 || cards.Count == 0 {
			result.Reset = object{"credits": credits}
		}
	}
	return result
}

func magpieWindowSeconds(name string) int {
	n, unit, _ := strings.Cut(name, " ")
	value, err := strconv.Atoi(n)
	if err != nil || value <= 0 || value > 3650 {
		return 0
	}
	switch unit {
	case "hours":
		return value * 3600
	case "days":
		return value * 86400
	}
	return 0
}

var errMagpieResetUnknown = errors.New("无法确认喜鹊的自动用卡设置，已暂停本次操作")

func magpieResetGuard(p profile) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return errMagpieResetUnknown
	}
	paths := []string{filepath.Join(home, ".config", "magpie", "settings.json")}
	if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		paths = append(paths, filepath.Join(x, "magpie", "settings.json"))
	}
	bin := magpieBinary()
	if bin != "" {
		base := filepath.Dir(bin)
		if runtime.GOOS == "darwin" {
			base = filepath.Dir(filepath.Dir(filepath.Dir(base)))
		}
		paths = append(paths, filepath.Join(base, "data", "settings.json"))
	}
	return checkMagpieReset(p, paths, bin != "")
}

func checkMagpieReset(p profile, paths []string, installed bool) error {
	found := false
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var config *struct{ CodexAutoReset []string }
		if err != nil || json.Unmarshal(raw, &config) != nil || config == nil {
			return errMagpieResetUnknown
		}
		found = true
		for _, user := range config.CodexAutoReset {
			// 喜鹊会在团队邮箱后追加套餐和工作区，Tide 不能据此排除同账号。
			user, _, _ = strings.Cut(strings.TrimSpace(user), " · ")
			email := strings.TrimSpace(p.Email)
			if user == "" || email == "" {
				return errMagpieResetUnknown
			}
			if strings.EqualFold(user, email) {
				return errors.New("喜鹊已为此账号启用自动用卡")
			}
			if !strings.Contains(user, "@") || !strings.Contains(email, "@") {
				return errMagpieResetUnknown
			}
		}
	}
	if installed && !found {
		return errMagpieResetUnknown
	}
	return nil
}
