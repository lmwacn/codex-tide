//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"slices"
	"strconv"
	"strings"
	"time"
)

type preferences struct {
	Startup string `json:"startup"`
}

func inspectPreferences() preferences {
	state, err := startupState()
	if err != nil {
		state = "无法检测"
	}
	return preferences{Startup: state}
}

func releaseVersion(value string) ([3]int, error) {
	var parsed [3]int
	parts := strings.Split(strings.TrimPrefix(value, "v"), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsed, errors.New("无法比较版本号")
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil {
			return parsed, errors.New("无法比较版本号")
		}
		parsed[i] = int(n)
	}
	return parsed, nil
}

func checkRelease(current string) (string, error) {
	client := http.Client{Timeout: 10 * time.Second}
	response, err := client.Get("https://api.github.com/repos/lmwacn/codex-tide/releases/latest")
	if err != nil {
		return "", errors.New("无法连接 GitHub，请稍后重试")
	}
	defer response.Body.Close()
	return releaseMessage(current, response.StatusCode, response.Body)
}

func releaseMessage(current string, status int, body io.Reader) (string, error) {
	if status == http.StatusNotFound {
		return "GitHub 暂无可用的正式发行版", nil
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("检查更新失败，GitHub 返回 HTTP %d", status)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&release); err != nil {
		return "", errors.New("无法读取 GitHub 发行版信息")
	}
	local, err := releaseVersion(current)
	if err != nil {
		return "", err
	}
	latest, err := releaseVersion(release.Tag)
	if err != nil {
		return "", err
	}
	if slices.Compare(latest[:], local[:]) > 0 {
		return "发现新版本 " + release.Tag + "，可前往 GitHub 下载", nil
	}
	return "已是最新版本", nil
}
