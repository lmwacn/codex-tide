//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type resetRecord struct {
	Label   string    `json:"label"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Status  string    `json:"status"`
	At      time.Time `json:"at"`
	Account string    `json:"account"`
	Card    string    `json:"card"`
	Request string    `json:"request"`
}

const resetHistoryFile = "reset-history.json"

func readResetHistory(root string) ([]resetRecord, error) {
	data, err := readRegular(filepath.Join(root, resetHistoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []resetRecord
	if json.Unmarshal(data, &rows) != nil || rows == nil {
		return nil, errors.New("重置卡记录损坏，已暂停使用")
	}
	return rows, nil
}

func useReset(ctx context.Context, root string, q quotaClient, p profile, policy resetPolicy, manual bool, expected resetCandidate, allowed func() bool, before func()) (resetRecord, error) {
	row := resetRecord{At: time.Now(), Label: p.Label, Reason: expected.Reason, Status: "skipped", Message: "重置条件已变化"}
	if p.Err != nil {
		return row, p.Err
	}
	if expected.ID == "" || (!manual && !policy.Enabled) || (allowed != nil && !allowed()) {
		return row, nil
	}
	lock, err := lockStore(filepath.Join(root, ".reset-cards.lock"))
	if err != nil {
		return row, err
	}
	defer lock.Close()
	data, err := readRegular(p.Path)
	if err != nil {
		return row, err
	}
	auth, err := decodeCredentials(data)
	if err != nil {
		return row, err
	}
	if auth.ID == "" || p.ID != auth.ID {
		return row, errors.New("无法确认重置卡所属账号，请刷新")
	}
	row.Account = fmt.Sprintf("%x", sha256.Sum256([]byte(auth.ID)))
	row.Card = fmt.Sprintf("%x", sha256.Sum256([]byte(expected.ID)))
	rows, err := readResetHistory(root)
	if err != nil {
		return row, err
	}
	for _, prior := range rows {
		if prior.Account != row.Account {
			continue
		}
		if (prior.Card == row.Card && (prior.Status == "pending" || prior.Status == "reset")) || (!manual && time.Since(prior.At) < 5*time.Minute) {
			row.Message = "近期已提交重置，请先刷新核对"
			return row, nil
		}
	}
	usage, err := q.get(ctx, "/backend-api/wham/usage", auth)
	if err != nil {
		return row, err
	}
	credits, err := q.get(ctx, "/backend-api/wham/rate-limit-reset-credits", auth)
	if err != nil {
		return row, err
	}
	card, ok := resetCandidateFor(quotaResult{Usage: usage, Reset: credits, Windows: quotaWindows(usage)}, policy, manual, time.Now())
	if !ok || card.ID != expected.ID || !card.Expires.Equal(expected.Expires) {
		return row, nil
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return row, err
	}
	nonce[6] = nonce[6]&15 | 64
	nonce[8] = nonce[8]&63 | 128
	row.Request = fmt.Sprintf("%x-%x-%x-%x-%x", nonce[:4], nonce[4:6], nonce[6:8], nonce[8:10], nonce[10:])
	body, err := json.Marshal(map[string]string{"credit_id": card.ID, "redeem_request_id": row.Request})
	if err != nil {
		return row, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.base+"/backend-api/wham/rate-limit-reset-credits/consume", bytes.NewReader(body))
	if err != nil {
		return row, err
	}
	req.Header.Set("Authorization", "Bearer "+auth.Token)
	req.Header.Set("ChatGPT-Account-Id", auth.ID)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if allowed != nil && !allowed() {
		return row, nil
	}
	if err := ctx.Err(); err != nil {
		return row, err
	}
	if !card.Expires.IsZero() && !card.Expires.After(time.Now()) {
		return row, nil
	}

	// 先落盘，进程中断或响应丢失时不可自动重复扣卡。
	row.At, row.Reason, row.Status, row.Message = time.Now(), card.Reason, "pending", "结果待核实，请刷新额度"
	rows = append([]resetRecord{row}, rows...)
	save := func() error {
		rows[0] = row
		data, err := json.Marshal(rows)
		if err != nil {
			return err
		}
		return writePrivate(filepath.Join(root, resetHistoryFile), data)
	}
	if err := save(); err != nil {
		row.Status = "skipped"
		row.Message = "未能保存重置记录"
		return row, err
	}
	if before != nil {
		before()
	}
	client := *q.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return row, errors.New(row.Message)
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		var reply struct {
			Code string `json:"code"`
		}
		b, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil || json.Unmarshal(b, &reply) != nil || reply.Code == "" {
			return row, errors.New(row.Message)
		}
		switch reply.Code {
		case "reset":
			row.Status, row.Message = "reset", "已使用重置卡"
		case "nothing_to_reset":
			row.Status, row.Message = "skipped", "额度尚未使用，重置卡已保留"
		case "no_credit":
			row.Status, row.Message = "failed", "该账号没有可用重置卡"
		case "already_redeemed", "already_used":
			row.Status, row.Message = "failed", "该重置卡已被使用，请刷新额度"
		default:
			return row, errors.New(row.Message)
		}
	case response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != 408:
		row.Status, row.Message = "failed", fmt.Sprintf("重置请求被拒绝（HTTP %d）", response.StatusCode)
	default:
		return row, fmt.Errorf("HTTP %d，%s", response.StatusCode, row.Message)
	}
	err = save()
	if row.Status == "failed" {
		err = errors.Join(errors.New(row.Message), err)
	}
	return row, err
}
