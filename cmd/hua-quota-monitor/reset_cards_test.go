//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestResetPolicySelection(t *testing.T) {
	now := time.Now()
	card := func(id string, d time.Duration) object {
		return object{"id": id, "status": "available", "expires_at": now.Add(d).Format(time.RFC3339Nano)}
	}
	used := 91.0
	result := quotaResult{Windows: []quotaWindow{{Key: "main:18000", Used: &used}}, Reset: object{"credits": []any{card("late", 3*time.Hour), card("expired", -time.Minute), card("first", time.Hour), object{"id": "used", "status": "redeemed"}}}}
	p := defaultResetPolicy()
	check := func(manual, want bool) {
		t.Helper()
		got, ok := resetCandidateFor(result, p, manual, now)
		if ok != want || (ok && got.ID != "first") {
			t.Fatalf("策略 %+v 手动 %t，候选 %+v, %t", p, manual, got, ok)
		}
	}
	check(false, false)
	check(true, true)
	p.Enabled = true
	check(false, true)
	p.LeadMinutes = 15
	check(false, false)
	p.Mode = "quota"
	check(false, true)
	used = 20
	check(false, false)
	p.Mode = "smart"
	p.LeadMinutes = 120
	check(false, false)
	used = 60
	check(false, true)
	result.Cached = true
	check(true, false)
	result.Cached = false
	result.Reset["available_count"] = float64(0)
	check(false, false)
}

func TestResetSubmission(t *testing.T) {
	for _, tc := range []struct {
		name, response, status string
		blocked                bool
	}{
		{"success", `{"code":"reset","windows_reset":2}`, "reset", false},
		{"no usage", `{"code":"nothing_to_reset"}`, "skipped", false},
		{"used", `{"code":"already_redeemed"}`, "failed", false},
		{"unknown", `{}`, "pending", false},
		{"disabled", "", "skipped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := profile{ID: "fake", Path: filepath.Join(root, "mock.json"), Label: "测试"}
			if err := writePrivate(p.Path, []byte(`{"tokens":{"account_id":"fake","access_token":"mock-only"}}`)); err != nil {
				t.Fatal(err)
			}
			policy := defaultResetPolicy()
			policy.Enabled = true
			card := resetCandidate{ID: "fake-card", Expires: time.Now().UTC().Add(time.Hour)}
			var posts, notices atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/backend-api/wham/usage":
					fmt.Fprint(w, `{"rate_limit":{"primary_window":{"used_percent":98,"limit_window_seconds":18000}}}`)
				case "/backend-api/wham/rate-limit-reset-credits":
					fmt.Fprintf(w, `{"credits":[{"id":"fake-card","status":"available","expires_at":%q}]}`, card.Expires.Format(time.RFC3339Nano))
				case "/backend-api/wham/rate-limit-reset-credits/consume":
					var payload map[string]string
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload["credit_id"] != card.ID || len(payload["redeem_request_id"]) != 36 || notices.Load() != 1 {
						t.Error("提交参数或通知顺序不正确")
					}
					posts.Add(1)
					fmt.Fprint(w, tc.response)
				default:
					t.Errorf("意外请求 %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			calls := 0
			submit := func() (resetRecord, error) {
				return useReset(context.Background(), root, quotaClient{base: srv.URL, http: srv.Client()}, p, policy, false, card, func() bool { calls++; return !tc.blocked || calls == 1 }, func() { notices.Add(1) })
			}
			row, err := submit()
			if row.Status != tc.status || (err != nil) != (tc.status == "pending" || tc.status == "failed") {
				t.Fatalf("提交结果 %+v: %v", row, err)
			}
			if tc.blocked {
				if posts.Load() != 0 || notices.Load() != 0 || calls < 2 {
					t.Fatal("提交前未复核")
				}
				return
			}
			if retry, err := submit(); err != nil || retry.Status != "skipped" || posts.Load() != 1 || notices.Load() != 1 {
				t.Fatal("重复提交", retry, err)
			}
			rows, err := readResetHistory(root)
			if err != nil || len(rows) != 1 || rows[0].Status != tc.status {
				t.Fatal(rows, err)
			}
			raw, err := os.ReadFile(filepath.Join(root, resetHistoryFile))
			if err != nil || strings.Contains(string(raw), "mock-only") || strings.Contains(string(raw), card.ID) {
				t.Fatal("记录包含敏感值或无法读取", err)
			}
		})
	}
}
