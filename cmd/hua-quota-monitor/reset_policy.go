//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"strings"
	"time"
)

type resetPolicy struct {
	Enabled     bool   `json:"enabled"`
	Mode        string `json:"mode"`
	LeadMinutes int    `json:"minutes"`
	Threshold   int    `json:"threshold"`
	Force       bool   `json:"force"`
}

func defaultResetPolicy() resetPolicy {
	return resetPolicy{Mode: "expiry", LeadMinutes: 120, Threshold: 10}
}

func (p resetPolicy) validate() error {
	switch p.Mode {
	case "expiry", "quota", "smart":
	default:
		return errors.New("无效的重置卡使用方式")
	}
	if p.LeadMinutes < 1 || p.LeadMinutes > 43200 {
		return errors.New("提前时间应为 1 至 43200 分钟")
	}
	if p.Threshold < 0 || p.Threshold > 100 {
		return errors.New("剩余额度阈值应为 0 至 100")
	}
	return nil
}

type resetCandidate struct {
	ID      string
	Expires time.Time
	Reason  string
}

func resetCandidateFor(result quotaResult, policy resetPolicy, manual bool, now time.Time) (resetCandidate, bool) {
	var card resetCandidate
	if result.Cached || result.Err != nil || (!manual && (!policy.Enabled || policy.validate() != nil)) {
		return card, false
	}
	for _, source := range []object{mapAt(result.Usage, "rate_limit_reset_credits"), result.Reset} {
		if value, ok := source["available_count"]; ok {
			if n := numeric(value); n == nil || *n < 1 {
				return card, false
			}
		}
	}
	for _, raw := range listAt(result.Reset, "credits") {
		item, _ := raw.(object)
		id := strings.TrimSpace(textAt(item, "id"))
		kind := textAt(item, "reset_type")
		if id == "" || textAt(item, "status") != "available" || (kind != "" && kind != "codex_rate_limits") {
			continue
		}
		var expires time.Time
		if item["expires_at"] != nil {
			t, err := time.Parse(time.RFC3339Nano, textAt(item, "expires_at"))
			if err != nil || !t.After(now) {
				continue
			}
			expires = t
		}
		if card.ID == "" || (!expires.IsZero() && (card.Expires.IsZero() || expires.Before(card.Expires))) {
			card = resetCandidate{ID: id, Expires: expires}
		}
	}
	if card.ID == "" {
		return card, false
	}
	if manual {
		card.Reason = "手动使用"
		return card, true
	}
	remaining := 100.0
	for _, w := range result.Windows {
		if strings.HasPrefix(w.Key, "main:") && w.Used != nil && *w.Used > 0 && *w.Used <= 100 {
			remaining = min(remaining, 100-*w.Used)
		}
	}
	if remaining >= 100 {
		return resetCandidate{}, false
	}
	soon := !card.Expires.IsZero() && card.Expires.Sub(now) <= time.Duration(policy.LeadMinutes)*time.Minute
	switch {
	case policy.Mode != "expiry" && remaining <= float64(policy.Threshold):
		card.Reason = "额度不足"
	case soon && (policy.Mode == "expiry" || (policy.Mode == "smart" && remaining < 50)):
		card.Reason = "即将到期"
	case policy.Force && !card.Expires.IsZero() && card.Expires.Sub(now) <= 30*time.Minute:
		card.Reason = "最后 30 分钟"
	default:
		return resetCandidate{}, false
	}
	return card, true
}
