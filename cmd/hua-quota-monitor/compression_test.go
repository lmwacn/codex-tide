//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const compactTurn = `{"model":"normal","stream":true,"input":[{"role":"user","content":"当前任务"},{"type":"compaction_trigger"}]}`

func TestCompressionAcrossAccounts(t *testing.T) {
	for _, mode := range []string{"smart", "local", "native", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				b := string(raw)
				if strings.Contains(b, tideSummaryMark) {
					t.Error("专用标记泄露至上游")
				}
				if mode == "native" {
					if !strings.Contains(b, "compaction_trigger") || strings.Contains(b, "custom") {
						t.Error("原生压缩被改写")
					}
					fmt.Fprint(w, `data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"compaction","encrypted_content":"original"}]}}`+"\n\n")
					return
				}
				if n == 1 && mode != "local" {
					if !strings.Contains(b, summaryInstruction) || !strings.Contains(b, `"model":"custom"`) || strings.Contains(b, "compaction_trigger") || !strings.Contains(b, "当前任务") {
						t.Error("压缩请求重写错误")
					}
					if mode == "unavailable" {
						w.WriteHeader(503)
						return
					}
				} else {
					expected := "当前任务"
					if mode == "smart" {
						expected = "[REDACTED]已经验收"
					}
					if r.Header.Get("ChatGPT-Account-Id") != "beta" || !strings.Contains(b, expected) || !strings.Contains(b, "继续") || !strings.Contains(b, codexSummaryPrefix) || strings.Contains(b, "custom") {
						t.Error("续接丢失历史或模型错误")
					}
				}
				fmt.Fprint(w, summaryStream)
			})
			g.compression = func() (string, string) {
				if mode == "unavailable" {
					return "smart", "custom"
				}
				return mode, "custom"
			}
			w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
			if mode == "native" {
				if calls.Load() != 1 || !strings.Contains(w.Body.String(), "original") {
					t.Fatal("原生密文未保留")
				}
				return
			}
			var events responseEvents
			events.feed(w.Body.Bytes())
			seals := sealedOutputs(events.response)
			if len(seals) != 1 || !strings.HasPrefix(seals[0], tideSummaryMark) {
				t.Fatal("未返回压缩项")
			}
			g.backoff("alpha", time.Hour)
			next := strings.Replace(sealedTurn, "native-secret", seals[0], 1)
			w = nativeCall(g, "POST", "/responses", strings.NewReader(next), nil)
			want := int32(2)
			if mode == "local" {
				want = 1
			}
			if w.Code != 200 || calls.Load() != want {
				t.Fatal(w.Code, calls.Load())
			}
		})
	}
}

func TestPortQueueResume(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("本地压缩不应调用模型") })
	g.compression = func() (string, string) { return "local", "" }
	g.portQueue = &rolloutQueue{home: home, root: root}
	w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), func(r *http.Request) { r.Header.Set("Thread-Id", historyTestA) })
	var ev responseEvents
	ev.feed(w.Body.Bytes())
	var res struct{ Output []json.RawMessage }
	if json.Unmarshal(ev.response, &res) != nil || len(res.Output) != 1 {
		t.Fatal("未生成摘要")
	}
	path := makeHistoryPath(t, home, "12", historyTestPrefix+historyTestA+".jsonl")
	line := fmt.Sprintf("{\"type\":\"compacted\",\"payload\":{\"replacement_history\":[%s]}}\n", res.Output[0])
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	q := &rolloutQueue{home: home, root: root}
	if err := q.drain(context.Background()); !errors.Is(err, errRolloutBusy) {
		t.Fatal("没有写锁目录时必须跳过", err)
	}
	if err := os.Mkdir(filepath.Join(home, "thread-writer-locks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := q.drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || len(got) != len(line) || !bytes.Contains(got, []byte("当前任务")) || bytes.Contains(got, []byte(tideSummaryMark)) || !json.Valid(got) {
		t.Fatal("转换未保持文本或记录长度", err)
	}
	if entries, err := os.ReadDir(q.dir()); err != nil || len(entries) != 0 {
		t.Fatal("待办未清理", err)
	}
}

func TestSmartCompressionUsesLocalOnRefusal(t *testing.T) {
	for _, code := range []int{400, 403, 422, 429, 502, 503, 200} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(code)
				if code == 200 {
					fmt.Fprint(w, strings.Replace(summaryStream, "内部项目", strings.Repeat("z", maxHandoff+1), 1))
				}
			})
			w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
			var ev responseEvents
			ev.feed(w.Body.Bytes())
			seals := sealedOutputs(ev.response)
			if calls.Load() != 1 || w.Code != 200 || len(seals) != 1 {
				t.Fatal(calls.Load(), w.Code)
			}
			msg, err := decodeHandoff(seals[0])
			if err != nil || !bytes.Contains(msg, []byte("当前任务")) {
				t.Fatal("未保留本地上下文", err)
			}
		})
	}
}

func TestLocalCompressLegacySeal(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("不应调用模型") })
	g.compression = func() (string, string) { return "local", "" }
	if err := g.saveSummary("native-secret", "alpha", handoffMessage("旧任务进度")); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(sealedTurn, "]}", `,{"type":"compaction_trigger"}]}`, 1)
	w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil)
	var ev responseEvents
	ev.feed(w.Body.Bytes())
	seals := sealedOutputs(ev.response)
	if w.Code != 200 || len(seals) != 1 {
		t.Fatal(w.Code)
	}
	msg, err := decodeHandoff(seals[0])
	if err != nil || !bytes.Contains(msg, []byte("旧任务进度")) {
		t.Fatal("旧版摘要丢失", err)
	}
}

func TestSummaryCooldown(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	})
	g.compression = func() (string, string) { return "smart", "" }
	call := func(session, model string, want int32, code int) {
		t.Helper()
		w := nativeCall(g, "POST", "/responses", strings.NewReader(strings.Replace(compactTurn, "normal", model, 1)), func(r *http.Request) { r.Header.Set("Session-Id", session) })
		if w.Code != code || calls.Load() != want {
			t.Fatalf("摘要回退结果不符，HTTP %d，模型请求 %d，预期 %d", w.Code, calls.Load(), want)
		}
	}
	for i := int32(1); i <= 3; i++ {
		call("a", "x", i, http.StatusOK)
	}
	call("a", "x", 3, http.StatusBadRequest)
	call("b", "x", 4, http.StatusOK)
	call("a", "y", 5, http.StatusOK)
	call("a", "x", 5, http.StatusBadRequest)
}

func TestSummaryGuardReset(t *testing.T) {
	var f compactFails
	for _, code := range []int{401, 403, 500, 500} {
		f.failed("a", code)
	}
	if f.held("a") {
		t.Fatal("授权失败不应计数")
	}
	f.done("a")
	f.failed("a", 502)
	if f.held("a") {
		t.Fatal("成功摘要应清零")
	}
	f.failed("a", 502)
	f.failed("a", 502)
	if !f.held("a") {
		t.Fatal("未暂停重复请求")
	}
	f.m["a"] = compactFail{n: 3, last: time.Now().Add(-5 * time.Minute)}
	f.failed("a", 502)
	if f.held("a") {
		t.Fatal("暂停过期后应重新计数")
	}
}

func TestPlainSummaryRetry(t *testing.T) {
	for _, code := range []int{200, 400, 404, 405, 413, 422, 501, 502} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("ChatGPT-Account-Id") != "alpha" {
					t.Error("重试换了账号")
				}
				if calls.Add(1) == 1 {
					w.WriteHeader(code)
					if code == 200 {
						fmt.Fprint(w, `data: {"type":"response.completed","response":{"id":"resp_x","status":"completed","usage":{"input_tokens":23,"output_tokens":0},"output":[]}}`+"\n\n")
					} else {
						fmt.Fprint(w, `{"error":{"message":"Unsupported input item: agent_message"}}`)
					}
					return
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Contains(raw, []byte("[REDACTED]")) || !bytes.Contains(raw, []byte("当前任务")) || r.Header.Get("Session_id") != "" {
					t.Error("重试丢失可见文字、未脱敏或重复关联原会话")
				}
				for _, k := range []string{"内部项目", "工具原文", "代理私信", "隐藏内容", "自定义数据", "prompt_cache_key", "input_image"} {
					if bytes.Contains(raw, []byte(k)) {
						t.Errorf("重试输入不应包含 %s", k)
					}
				}
				fmt.Fprint(w, strings.Replace(summaryStream, `"id":"resp_transfer"`, `"id":"resp_transfer","usage":{"input_tokens":7,"output_tokens":4}`, 1))
			})
			var final routeEntry
			g.publish = func(row routeEntry) { final = row }
			body := `{"model":"normal","stream":true,"prompt_cache_key":"cache","metadata":{"foo":"自定义数据"},"input":[{"role":"user","content":[{"type":"input_text","text":"当前任务 内部项目"}]},{"type":"function_call_output","output":"工具原文"},{"role":"assistant","content":"代理私信","recipient":"subagent"},{"type":"reasoning","text":"隐藏内容"},{"type":"compaction_trigger"}]}`
			w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil)
			var ev responseEvents
			ev.feed(w.Body.Bytes())
			seals := sealedOutputs(ev.response)
			if w.Code != 200 || calls.Load() != 2 || len(seals) != 1 {
				t.Fatal(w.Code, calls.Load(), len(seals), w.Body.String())
			}
			msg, err := decodeHandoff(seals[0])
			if err != nil || !bytes.Contains(msg, []byte("已经验收")) {
				t.Fatal("未采用重试结果", err)
			}
			if code == 200 && (final.Tokens == nil || final.Tokens.Input != 30 || final.Tokens.Output != 4 || final.Tokens.Samples != 2) {
				t.Fatal("空摘要与重试用量没有合并", final.Tokens)
			}
		})
	}
}

func TestPlainSummaryRetryOnce(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(413)
	})
	w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), tideSummaryMark) || calls.Load() != 2 {
		t.Fatal("重试次数或本地回退错误", w.Code, calls.Load())
	}
}

func TestCompressionContextBudget(t *testing.T) {
	for _, stop := range []bool{false, true} {
		g := newNativeGateway(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		g.client.Transport = nativeTransport(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			if !ok || time.Until(deadline) < 4*time.Minute-time.Second || time.Until(deadline) > 4*time.Minute {
				t.Error("应由上游请求承担四分钟预算")
			}
			if stop {
				cancel()
				return nil, context.Canceled
			}
			return nil, context.DeadlineExceeded
		})
		w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), func(r *http.Request) { *r = *r.WithContext(ctx) })
		cancel()
		if strings.Contains(w.Body.String(), tideSummaryMark) == stop {
			t.Fatalf("用户取消 %v 时本地回退错误", stop)
		}
	}
	// 真正过期的上游上下文不能影响仍然连接的客户端。
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) { t.Error("过期请求仍访问上游") })
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "http://localhost/native/v1/responses", nil)
	upstream, cancel := context.WithDeadline(r.Context(), time.Now().Add(-time.Second))
	defer cancel()
	body, _, _ := withoutCompactTrigger([]byte(compactTurn))
	g.attempt(upstream, w, r, body, "a", g.accounts()[0], false, &routeEntry{}, nil, true, false)
	if !strings.Contains(w.Body.String(), tideSummaryMark) {
		t.Fatal("预算到期后没有本地摘录")
	}
}

func TestPlainSummaryVisibleFields(t *testing.T) {
	body := []byte(`{"model":"test","previous_response_id":"private-response","input":[{"type":"message","role":"user","content":[{"type":"input_file","file_id":"private-id"},{"type":"input_image","image_url":"private-url"},{"type":"input_text","text":"public"}]},{"type":"message","role":"assistant","channel":"analysis","content":"private-analysis"},{"type":"message","role":"developer","content":"private-dev"},{"type":"item_reference","id":"private-item"},{"type":"compaction","encrypted_content":"private-seal"}]}`)
	plain := plainSummaryRequest(body)
	if !bytes.Contains(plain, []byte("public")) || bytes.Contains(plain, []byte("private-")) {
		t.Fatal("重试错误地包含了私有数据或丢失公开消息")
	}
	if plainSummaryRequest([]byte(`{"model":"test","input":[{"type":"item_reference","id":"private-item"}]}`)) != nil {
		t.Fatal("仅有私有引用的请求不应该重试")
	}
}

func TestPlainSummaryRetryCooldown(t *testing.T) {
	for _, tc := range []struct {
		status int
		reset  bool
		wait   int
	}{{401, false, 60}, {429, false, 179}, {429, true, 320}} {
		t.Run(fmt.Sprint(tc.status, "/", tc.wait), func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.WriteHeader(405)
					return
				}
				w.Header().Set("Retry-After", "179")
				w.WriteHeader(tc.status)
				if tc.reset {
					fmt.Fprintf(w, `{"error":{"type":"usage_limit_reached","resets_at":%d}}`, time.Now().Unix()+320)
				}
			})
			w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
			delta := time.Until(g.cooldown["alpha"]) - time.Duration(tc.wait)*time.Second
			if calls.Load() != 2 || w.Code != 200 || !strings.Contains(w.Body.String(), tideSummaryMark) || delta < -2*time.Second || delta > time.Second || !g.cooldown["beta"].IsZero() {
				t.Fatal("重试冷却或本地回退错误", w.Code, calls.Load(), delta)
			}
		})
	}
}
