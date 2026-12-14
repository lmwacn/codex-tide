//go:build (darwin && cgo) || windows

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"strings"
)

func digestID(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func mailKey(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	if strings.Count(email, "@") != 1 || strings.ContainsAny(email, " ·\t\r\n") || strings.HasPrefix(email, "@") || strings.HasSuffix(email, "@") {
		return ""
	}
	return digestID(email)
}

func (p profile) identity() string {
	if p.ID != "" {
		return "local-" + digestID(p.ID)
	}
	if key := mailKey(p.Email); key != "" {
		return "mail-" + key
	}
	return ""
}

func (s monitorSettings) note(p profile) string {
	return s.Notes[p.identity()]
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
	if note == "" {
		delete(next.Notes, key)
	} else {
		next.Notes[key] = note
	}
	return c.saveMonitorLocked(next)
}
