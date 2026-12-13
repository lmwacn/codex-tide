//go:build (darwin && cgo) || windows

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 两种来源只持久化展示所需的字段，不保存接口原始响应、授权信息或用卡 ID。
type monitorRow struct {
	Key      string        `json:"key"`
	Label    string        `json:"display_name"`
	Magpie   bool          `json:"magpie,omitempty"`
	MailKey  string        `json:"mail_key,omitempty"`
	Plan     string        `json:"plan,omitempty"`
	Windows  []quotaWindow `json:"windows,omitempty"`
	Count    *float64      `json:"available_count,omitempty"`
	Expiry   []string      `json:"expires_at,omitempty"`
	Observed time.Time     `json:"observed_at"`
}

func digestID(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func mailKey(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if strings.Count(email, "@") != 1 || strings.ContainsAny(email, " ·\t\r\n") || strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") {
		return ""
	}
	return digestID(email)
}

func (p profile) identity() string {
	if p.Magpie {
		return p.Name
	}
	if p.ID != "" {
		return "local-" + digestID(p.ID)
	}
	if key := mailKey(p.Email); key != "" {
		return "mail-" + key
	}
	return ""
}

func (c *menuController) snapshotPath() string {
	return filepath.Join(c.store.root, "monitor-accounts.json")
}

func (c *menuController) saveSnapshotLocked() error {
	rows := make([]monitorRow, 0, len(c.profiles))
	for _, p := range c.profiles {
		key := p.identity()
		if key == "" {
			continue
		}
		r := c.results[p.Name]
		row := monitorRow{Key: key, Label: p.Label, Magpie: p.Magpie, MailKey: p.MailKey, Plan: textAt(r.Usage, "plan_type"), Windows: r.Windows, Count: numeric(mapAt(r.Usage, "rate_limit_reset_credits")["available_count"]), Observed: r.Observed}
		for _, value := range listAt(r.Reset, "credits") {
			credit, _ := value.(object)
			if at := textAt(credit, "expires_at"); at != "" {
				row.Expiry = append(row.Expiry, at)
			}
		}
		rows = append(rows, row)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return writePrivate(c.snapshotPath(), data)
}

func (c *menuController) loadSnapshot() ([]profile, map[string]quotaResult, error) {
	raw, err := readRegular(c.snapshotPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var rows []monitorRow
	if json.Unmarshal(raw, &rows) != nil || rows == nil {
		return nil, nil, errors.New("监控快照损坏")
	}
	var remote []profile
	results := map[string]quotaResult{}
	for _, row := range rows {
		if row.Key == "" {
			continue
		}
		if row.Magpie {
			if !strings.HasPrefix(row.Key, "magpie-") || !aliasPattern.MatchString(row.Key) {
				return nil, nil, errors.New("无效的喜鹊账号标识")
			}
			remote = append(remote, profile{Name: row.Key, Label: row.Label, ID: row.Key, Magpie: true, MailKey: row.MailKey})
		}
		r := quotaResult{Usage: object{"plan_type": row.Plan}, Windows: row.Windows, Observed: row.Observed, Cached: true}
		limit := object{}
		for _, w := range row.Windows {
			if !strings.HasPrefix(w.Key, "main:") {
				continue
			}
			key := "primary_window"
			if len(limit) > 0 {
				key = "secondary_window"
			}
			entry := object{"limit_window_seconds": float64(w.Seconds)}
			if w.Used != nil {
				entry["used_percent"] = *w.Used
			}
			if w.Reset != nil {
				entry["reset_at"] = *w.Reset
			}
			limit[key] = entry
		}
		r.Usage["rate_limit"] = limit
		if row.Count != nil {
			r.Usage["rate_limit_reset_credits"] = object{"available_count": *row.Count}
		}
		var cards []any
		for _, at := range row.Expiry {
			cards = append(cards, object{"expires_at": at})
		}
		if len(cards) > 0 {
			r.Reset = object{"credits": cards}
		}
		results[row.Key] = r
	}
	return remote, results, nil
}

// 邮箱仅用于合并展示。团队标识、重复邮箱和名字相同都不能证明是同一账号。
func combineProfiles(local, remote []profile, pin string) []profile {
	counts := map[string]int{}
	for _, p := range local {
		counts[mailKey(p.Email)]++
	}
	for _, p := range remote {
		counts[p.MailKey]++
	}
	rows := append([]profile(nil), local...)
	byMail := map[string]int{}
	for i, p := range rows {
		if k := mailKey(p.Email); k != "" && counts[k] == 2 {
			byMail[k] = i
		}
	}
	for _, p := range remote {
		if i, ok := byMail[p.MailKey]; ok {
			rows[i].Linked = p.Name
			rows[i].SwitchUser = p.SwitchUser
			rows[i].Active = rows[i].Active || p.Active
			if p.Name == pin {
				pin = rows[i].Name
			}
			continue
		}
		if !containsProfile(rows, p.Name) {
			rows = append(rows, p)
		}
	}
	for _, p := range local {
		if p.Active {
			for i := range rows {
				rows[i].Active = rows[i].Name == p.Name
			}
			break
		}
	}
	if containsProfile(rows, pin) {
		for i := range rows {
			rows[i].Selected = rows[i].Name == pin
		}
	}
	return rows
}

func (s monitorSettings) note(p profile) string {
	if value, ok := s.Notes[p.identity()]; ok {
		return value
	}
	if p.Linked != "" {
		return s.Notes[p.Linked]
	}
	return ""
}

func (c *menuController) saveNoteLocked(p profile, note string) error {
	key := p.identity()
	if key == "" || c.mutating || !containsProfile(c.profiles, p.Name) {
		return errors.New("请刷新后再设置备注")
	}
	if note != "" && !validLabel(note) {
		return errors.New("备注最多 64 个字符，不能包含控制字符")
	}
	next := c.monitor
	next.Notes = maps.Clone(next.Notes)
	if next.Notes == nil {
		next.Notes = map[string]string{}
	}
	for _, id := range []string{key, p.Linked} {
		if id == "" {
			continue
		}
		if note == "" {
			delete(next.Notes, id)
		} else {
			next.Notes[id] = note
		}
	}
	return c.saveMonitorLocked(next)
}
