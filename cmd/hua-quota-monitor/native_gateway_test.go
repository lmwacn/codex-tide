//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

type nativeTransport func(*http.Request) (*http.Response, error)

func (f nativeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newNativeGateway(t *testing.T, upstream http.HandlerFunc) *modelGateway {
	t.Helper()
	g := testGateway(t, upstream)
	g.nativeAuthFile = filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(g.nativeAuthFile, nativeTestAuth(), 0600); err != nil {
		t.Fatal(err)
	}
	return g
}

func nativeCall(g *modelGateway, method, path string, body io.Reader, amend func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+g.host+nativePrefix+path, body)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("ChatGPT-Account-Id", "fake-tide")
	r.Header.Set("Authorization", "Bearer fake-client")
	r.Header.Set("Session-Id", "private-session")
	r.Header.Set("Cookie", "private")
	if amend != nil {
		amend(r)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w
}

func TestNativeGatewayAuthentication(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("无效请求被转发") })
	failed := 0
	g.nativeFailed = func(code int, _ bool) { failed = code }
	g.verified = func() { t.Error("无效请求触发验证") }
	if w := nativeCall(g, "GET", "/responses", nil, func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }); w.Code != 426 || failed != 0 {
		t.Fatal("WebSocket 回退错误")
	}
	for _, amend := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://example.org") },
		func(r *http.Request) { r.RemoteAddr = "192.0.2.1:3300" },
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+g.key) },
		func(r *http.Request) { r.Header.Add("Authorization", "Bearer fake-client") },
		func(r *http.Request) { r.Header.Set("ChatGPT-Account-Id", "other") },
	} {
		if w := nativeCall(g, "POST", "/responses", strings.NewReader("{}"), amend); w.Code != 403 {
			t.Fatalf("鉴权失败应为 403，实际 %d", w.Code)
		}
	}
	if failed != 0 {
		t.Fatal("未认证的请求修改了接管状态")
	}
	if err := os.WriteFile(g.nativeAuthFile, []byte(`{"tokens":{"account_id":"fake-tide","access_token":"changed"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if w := nativeCall(g, "POST", "/responses", strings.NewReader("{}"), nil); w.Code != 403 || failed != 0 {
		t.Fatal("旧令牌仍有效或改变了接管状态")
	}
}

func TestNativeGatewayCompressedStream(t *testing.T) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	payload := encoder.EncodeAll([]byte(`{"model":"gpt-5.4","stream":true,"input":"内部项目"}`), nil)
	for _, complete := range []bool{false, true} {
		g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fake-alpha" || r.Header.Get("ChatGPT-Account-Id") != "alpha" || r.Header.Get("Cookie") != "" || r.Header.Get("Session_id") == "" || r.Header.Get("Session_id") == "private-session" || r.Header.Get("Content-Encoding") != "" || r.Header.Get("X-Tide-Source") != "" {
				t.Error("上游身份或请求头错误")
			}
			data, err := io.ReadAll(r.Body)
			if err != nil || bytes.Contains(data, []byte("内部项目")) || !bytes.Contains(data, []byte("[REDACTED]")) {
				t.Error("原生压缩请求未脱敏")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.created\"}\n\n")
			if complete {
				fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"status\":\"completed\"}}\n\n")
			}
		})
		verified, failed := false, 0
		g.verified = func() { verified = true }
		g.nativeFailed = func(code int, _ bool) { failed = code }
		w := nativeCall(g, "POST", "/responses", bytes.NewReader(payload), func(r *http.Request) { r.Header.Set("Content-Encoding", "zstd") })
		if w.Code != 200 || verified != complete || (complete && failed != 0) || (!complete && failed != 502) {
			t.Fatalf("code=%d verified=%v failed=%d", w.Code, verified, failed)
		}
	}
}

func TestNativeGatewayModelDirectory(t *testing.T) {
	g := newNativeGateway(t, nil)
	calls := 0
	g.verified = func() { t.Error("查询目录不能验证接管") }
	g.client.Transport = nativeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://chatgpt.com/backend-api/codex/models?client_version=0.177.3" || r.Header.Get("Authorization") != "Bearer fake-client" || r.Header.Get("ChatGPT-Account-Id") != "fake-tide" || r.Header.Get("Cookie") != "" || r.Header.Get("Session-Id") != "" {
			t.Error("目录地址或身份错误")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"secret"}}, Body: io.NopCloser(strings.NewReader(`{"models":[]}`))}, nil
	})
	if w := nativeCall(g, "GET", "/models?client_version=0.177.3&extra=1", nil, nil); w.Code != 400 || calls != 0 {
		t.Fatal("额外目录参数未拦截")
	}
	if w := nativeCall(g, "GET", "/models?client_version=0.177.3", nil, nil); w.Code != 200 || w.Header().Get("Set-Cookie") != "" || calls != 1 {
		t.Fatal("查询目录失败")
	}
}

type cancelAfterFlush struct {
	*httptest.ResponseRecorder
	cancel func()
}

func (w cancelAfterFlush) Flush() {
	w.ResponseRecorder.Flush()
	w.cancel()
}

func TestNativeCloseAfterFlush(t *testing.T) {
	for _, complete := range []bool{false, true} {
		g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, deltaLine)
			if complete {
				fmt.Fprint(w, usageLine+"data: [DO")
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
				t.Error("未结束上游请求")
			}
		})
		var final routeEntry
		g.publish = func(row routeEntry) { final = row }
		verified := false
		g.verified = func() { verified = true }
		r := httptest.NewRequest("POST", "http://"+g.host+nativePrefix+"/responses", strings.NewReader(`{"model":"test","input":"ok","stream":true}`))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer fake-client")
		r.Header.Set("Session-Id", "test-after-flush")
		ctx, cancel := context.WithCancel(r.Context())
		g.ServeHTTP(cancelAfterFlush{httptest.NewRecorder(), cancel}, r.WithContext(ctx))
		cancel()
		if verified != complete || final.interrupted == complete || (final.Tokens != nil) != complete || (len(g.sessions) > 0) != complete {
			t.Fatalf("完成事件 %v 验证 %v 记录 %+v", complete, verified, final)
		}
	}
}

func TestNativeConflictKeepsVerification(t *testing.T) {
	c := menuController{store: newTestStore(t), takeover: connectionState{Managed: true, Verified: true}}
	srv := &http.Server{}
	c.gateway.server = srv
	raw, err := json.Marshal(takeoverSnapshot{Native: true, Verified: true, Key: c.gatewayFile("gateway.key")})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(c.store.root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = writePrivate(c.gatewayFile(takeoverFile), raw); err != nil {
		t.Fatal(err)
	}
	c.recordNativeFailure(srv, 409, true)
	if !c.takeover.Verified || !c.takeover.Conflict || !strings.Contains(c.takeover.Failure, "409") {
		t.Fatal(c.takeover)
	}
	c.markVerified(srv)
	if !c.takeover.Verified || c.takeover.Conflict || c.takeover.Failure != "" {
		t.Fatal(c.takeover)
	}
	c.recordNativeFailure(srv, 502, false)
	if c.takeover.Verified || c.takeover.Conflict || !strings.Contains(c.takeover.Failure, "502") {
		t.Fatal(c.takeover)
	}
}

func TestNativeUpstreamConflict(t *testing.T) {
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(409) })
	failed := false
	g.nativeFailed = func(code int, conflict bool) { failed = code == 409 && !conflict }
	w := nativeCall(g, "POST", "/responses", strings.NewReader(`{"model":"test","input":"ok"}`), nil)
	if !failed || w.Code != 409 {
		t.Fatal("上游冲突被误判为本地绑定错误")
	}
}
