//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lmwacn/codex-tide/internal/magpie/codexsummary"
)

var errEmptySummary = errors.New("模型返回空摘要")

// 参考喜鹊 v0.1.6343 codex_backend.go。普通错误、限流及授权拒绝均不追加模型调用。
func summaryCompatibilityError(resp *http.Response) bool {
	switch resp.StatusCode {
	case 404, 405, 413, 501:
		return true
	case 400, 422, 502:
	default:
		return false
	}
	prefix, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(prefix), resp.Body), resp.Body}
	if err != nil {
		return false
	}
	var data struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal(prefix, &data) != nil {
		return false
	}
	msg := strings.ToLower(data.Error.Message)
	return data.Error.Code == "unsupported_input_item" || data.Error.Code == "context_length_exceeded" ||
		strings.Contains(msg, "unsupported input item") || strings.Contains(msg, "unknown item type") ||
		strings.Contains(msg, "system messages are not allowed") ||
		(strings.Contains(msg, "item with id") && strings.Contains(msg, "not found"))
}

// 仅从已脱敏的可见对话重建请求。白名单之外的工具、引用、附件和元数据均不复制。
func plainSummaryRequest(body []byte) []byte {
	var q struct {
		Model string
		Input []excerptItem
	}
	if json.Unmarshal(body, &q) != nil || routeModel(q.Model) == "" {
		return nil
	}
	const maxText = 400000
	var lines []string
	left := maxText
	for i := len(q.Input) - 1; i >= 0 && left > 0; i-- {
		item := q.Input[i]
		if item.Type != "" && item.Type != "message" {
			continue
		}
		role, text := item.dialogue()
		if text == "" {
			continue
		}
		line := "[" + role + "]\n" + text + "\n\n"
		if len(line) > left {
			line = line[len(line)-left:]
			for len(line) > 0 && !utf8.RuneStart(line[0]) {
				line = line[1:]
			}
			left = 0
		} else {
			left -= len(line)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return nil
	}
	var text strings.Builder
	for i := len(lines) - 1; i >= 0; i-- {
		text.WriteString(lines[i])
	}
	out, _ := json.Marshal(object{
		"model": q.Model, "stream": true, "store": false, "tools": []any{}, "tool_choice": "none",
		"instructions": summaryInstruction, "input": []any{codexsummary.UserMessage(text.String()), codexsummary.UserMessage(summaryInstruction)},
	})
	return out
}

// 只在原账号上试一次。结果仍用原请求解析，不能把拼接后的历史当成用户的新消息。
func (g *modelGateway) retryPlainSummary(req *http.Request, plain, body []byte, account, name string, trace *routeEntry) ([]byte, error) {
	next, err := http.NewRequestWithContext(req.Context(), http.MethodPost, g.upstream, bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	next.Header = req.Header.Clone()
	next.Header.Del("Session_id")
	trace.Strategy += " → 纯文本摘要重试"
	trace.Accounts = append(trace.Accounts, name)
	g.notifyRoute(*trace)
	trace.compactStatus = http.StatusBadGateway
	resp, err := g.client.Do(next)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	trace.Accounts[len(trace.Accounts)-1] = fmt.Sprintf("%s (%d)", name, resp.StatusCode)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		trace.compactStatus = resp.StatusCode
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			g.backoff(account, time.Minute)
		case http.StatusTooManyRequests:
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			if readErr != nil {
				g.applyLimit(account, resp.Header, nil)
				return nil, readErr
			}
			g.applyLimit(account, resp.Header, data)
		}
		return nil, fmt.Errorf("纯文本摘要 HTTP %d", resp.StatusCode)
	}
	return portableSummaryResponse(resp.Body, body, trace)
}
