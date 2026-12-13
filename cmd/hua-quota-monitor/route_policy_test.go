//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSmartPrefersSoonestLargestWindowReset(t *testing.T) {
	now := time.Now().Truncate(time.Hour)
	window := func(seconds, hours int, used float64) quotaWindow {
		reset := float64(now.Add(time.Duration(hours) * time.Hour).Unix())
		return quotaWindow{Key: "main:test", Seconds: seconds, Used: &used, Reset: &reset}
	}
	c := menuController{profiles: []profile{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}}, results: map[string]quotaResult{}}
	c.gateway.settings.Accounts = []string{"a", "b"}
	g := modelGateway{accounts: c.gatewayAccounts, load: map[string]int{}}
	check := func(week, short quotaWindow, want string) {
		t.Helper()
		c.results["a"] = quotaResult{Usage: object{}, Windows: []quotaWindow{short, week}}
		c.results["b"] = quotaResult{Usage: object{}, Windows: []quotaWindow{window(604800, 48, 10), window(18000, 4, 10)}}
		got, _ := g.reserve(gatewayRoute{}, false, nil)
		if got.ID != want {
			t.Fatalf("实际 %s，预期 %s", got.ID, want)
		}
		g.load[got.ID]--
	}
	check(window(604800, 12, 60), window(18000, 5, 10), "a")
	check(window(604800, 72, 10), window(18000, 1, 10), "b")
	check(window(604800, 48, 60), window(18000, 2, 10), "a")
	check(window(604800, 12, 96), window(18000, 4, 10), "a")
	check(window(604800, 12, 10), window(18000, 2, 95), "b")
	missing := window(604800, 12, 10)
	missing.Reset = nil
	check(missing, window(18000, 1, 10), "b")
}

func TestGatewayCacheAffinity(t *testing.T) {
	for _, tc := range []struct {
		tokens      int
		age         time.Duration
		input, want string
	}{
		{1024, 30 * time.Minute, `"next"`, "alpha"},
		{1023, 30 * time.Minute, `"next"`, "beta"},
		{1024, 61 * time.Minute, `[{"role":"user","content":"next"}]`, "beta"},
		{12, 61 * time.Minute, `[{"type":"function_call_output","call_id":"abc","output":"ok"}]`, "alpha"},
	} {
		last := ""
		g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			last = r.Header.Get("ChatGPT-Account-Id")
			fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"status\":\"completed\",\"usage\":{\"input_tokens\":%d,\"output_tokens\":10}}}\n\n", tc.tokens)
		})
		call := func(input, want string) {
			t.Helper()
			w := nativeCall(g, "POST", "/responses", strings.NewReader(`{"model":"test","input":`+input+`}`), nil)
			if w.Code != 200 || last != want {
				t.Fatalf("%+v HTTP %d，实际 %s，预期 %s", tc, w.Code, last, want)
			}
		}
		call(`"hello"`, "alpha")
		if len(g.sessions) != 1 {
			t.Fatal("响应没有登记会话")
		}
		for k, s := range g.sessions {
			s.Seen = time.Now().Add(-tc.age)
			g.sessions[k] = s
		}
		accounts := g.accounts()
		accounts[0].remaining = 5
		g.accounts = func() []routeAccount { return append([]routeAccount(nil), accounts...) }
		call(tc.input, tc.want)
	}
}

func TestRateLimitDelay(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for header, want := range map[string]time.Duration{"7": 7 * time.Second, now.Add(2 * time.Minute).UTC().Format(http.TimeFormat): 2 * time.Minute, "bad": time.Minute} {
		if got := retryDelay(header, now); got != want {
			t.Fatal(header, got)
		}
	}
}

func TestBoundRouteNeverRotates(t *testing.T) {
	g := modelGateway{load: map[string]int{}, lastRoundRobin: "a", accounts: func() []routeAccount {
		return []routeAccount{{profile: profile{ID: "a"}, roundRobin: true, weight: 1}, {profile: profile{ID: "b"}, roundRobin: true, weight: 1}}
	}}
	prev := gatewayRoute{Account: g.accountHash("a")}
	if got, _ := g.reserve(prev, true, nil); got.ID != "a" {
		t.Fatal("冲突策略改变原账号")
	}
	if got, _ := g.reserve(prev, true, map[string]bool{"a": true}); got.ID != "" {
		t.Fatal("原账号已尝试，不应转发私有引用")
	}
}

func TestLocalFallbackStillObservesRetryAfter(t *testing.T) {
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	})
	g.compression = func() (string, string) { return "smart", "" }
	w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
	if w.Code != 200 || time.Until(g.cooldown["alpha"]) < 119*time.Second {
		t.Fatal(w.Code, g.cooldown)
	}
}
