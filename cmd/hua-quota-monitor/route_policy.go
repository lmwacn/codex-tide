//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 对照 Magpie v0.1.6343 internal/routes/strategies.go。主窗口按周期从长到短比较。
type quotaPriority struct {
	tier     int
	renewals []time.Time
}

func priorityFor(windows []quotaWindow, now time.Time) quotaPriority {
	var active []quotaWindow
	var p quotaPriority
	for _, w := range windows {
		if !strings.HasPrefix(w.Key, "main:") || w.Used == nil {
			continue
		}
		active = append(active, w)
		if *w.Used >= 98 {
			p.tier = 2
		} else if *w.Used >= 90 && w.Seconds != 604800 {
			p.tier = max(p.tier, 1)
		}
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].Seconds > active[j].Seconds })
	for _, w := range active {
		var at time.Time
		if w.Reset != nil && *w.Reset > float64(now.Unix()) {
			at = time.Unix(int64(*w.Reset), 0).Truncate(time.Hour)
		}
		p.renewals = append(p.renewals, at)
	}
	return p
}

func (p quotaPriority) compare(q quotaPriority) int {
	if p.tier != q.tier {
		return p.tier - q.tier
	}
	if p.tier != 0 {
		return 0
	}
	for i := 0; i < max(len(p.renewals), len(q.renewals)); i++ {
		var a, b time.Time
		if i < len(p.renewals) {
			a = p.renewals[i]
		}
		if i < len(q.renewals) {
			b = q.renewals[i]
		}
		if a.Equal(b) {
			continue
		}
		if a.IsZero() {
			return 1
		}
		if b.IsZero() {
			return -1
		}
		return a.Compare(b)
	}
	return 0
}

func retryDelay(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if sec, err := strconv.ParseUint(header, 10, 32); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return time.Minute
}

// 只在明确开启新用户回合时评估缓存。工具结果、私有引用和来源不明的回合仍保留原绑定。
func newUserTurn(input any) bool {
	if text, ok := input.(string); ok {
		return text != ""
	}
	items, ok := input.([]any)
	if !ok || len(items) == 0 {
		return false
	}
	last, _ := items[len(items)-1].(object)
	return last["role"] == "user" && (last["type"] == nil || last["type"] == "message")
}

// 临时限流只冷却，不重放本次请求。明确额度耗尽时才允许重新分配。
func (g *modelGateway) applyLimit(id string, header http.Header, data []byte) bool {
	var limit struct {
		Error struct {
			Type, Code string
			ResetsAt   int64 `json:"resets_at"`
		}
	}
	exhausted := json.Unmarshal(data, &limit) == nil && (limit.Error.Type == "usage_limit_reached" || limit.Error.Code == "insufficient_quota")
	now := time.Now()
	delay := retryDelay(header.Get("Retry-After"), now)
	if exhausted && limit.Error.ResetsAt > now.Unix() {
		delay = time.Unix(limit.Error.ResetsAt, 0).Sub(now)
	}
	g.backoff(id, delay)
	return exhausted
}
