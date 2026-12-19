package ai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// AI/Jev 响应体上限与错误信息截断长度，防止异常响应打爆内存或刷爆日志。
const (
	maxAIResponseBytes = 1 << 20 // 1MB
	maxErrorBodyBytes  = 512
)

// aiRetryDelay 429/5xx/网络错误重试退避（测试可置零）。
var aiRetryDelay = func(attempt int) time.Duration {
	return time.Duration(300<<attempt) * time.Millisecond
}

// isLocalHost 判断主机是否为本机（localhost / 回环 IP）。
func isLocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// validateBaseURL 校验 AI/Jev BaseURL：必须带 scheme 与 host；
// 非本机强制 https，避免 Bearer Key 明文传输（本机 Ollama 等允许 http）。
func validateBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("BaseURL 无效: %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLocalHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("BaseURL 非本机地址必须使用 https，拒绝以明文发送 API Key: host=%s", u.Host)
	default:
		return fmt.Errorf("BaseURL scheme 不支持 %q（仅 https，本机可用 http）", u.Scheme)
	}
}

// baseURLHost 提取 BaseURL 的 host 用于日志，避免把完整 URL
// （可能含路径/查询中的敏感信息）打进日志。
func baseURLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "(invalid)"
	}
	return u.Host
}

// truncateForError 把错误响应体截断到 512 字节（UTF-8 边界）再拼进 error/日志。
func truncateForError(body []byte) string {
	if len(body) <= maxErrorBodyBytes {
		return string(body)
	}
	cut := body[:maxErrorBodyBytes]
	for len(cut) > 0 && !utf8.Valid(cut) {
		cut = cut[:len(cut)-1]
	}
	return string(cut) + "…(已截断)"
}

// postJSONWithRetry 发送 JSON POST 并读取限量响应体。
// 对网络错误、429、5xx 做至多 3 次尝试（指数退避，429 尊重 Retry-After，封顶 10s）；
// 其余状态码直接返回。成功响应体超过 1MB 返回错误；
// 错误响应体只保留前 512 字节供上层拼 error/日志。
func postJSONWithRetry(ctx context.Context, client *http.Client, endpoint string, payload []byte, apiKey string) (int, []byte, error) {
	const maxAttempts = 3
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return 0, nil, fmt.Errorf("创建 HTTP 请求失败: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiKey)

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			if attempt == maxAttempts-1 || ctx.Err() != nil {
				break
			}
			if !waitRetry(ctx, aiRetryDelay(attempt)) {
				return 0, nil, ctx.Err()
			}
			continue
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAIResponseBytes+1))
		retryAfter := resp.Header.Get("Retry-After")
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if attempt == maxAttempts-1 || ctx.Err() != nil {
				break
			}
			if !waitRetry(ctx, aiRetryDelay(attempt)) {
				return 0, nil, ctx.Err()
			}
			continue
		}

		if resp.StatusCode == http.StatusOK && len(body) > maxAIResponseBytes {
			return resp.StatusCode, nil, fmt.Errorf("响应体超过大小上限 %d 字节", maxAIResponseBytes)
		}
		if len(body) > maxErrorBodyBytes && resp.StatusCode != http.StatusOK {
			body = body[:maxErrorBodyBytes]
		}

		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if !retryable || attempt == maxAttempts-1 {
			return resp.StatusCode, body, nil
		}

		delay := aiRetryDelay(attempt)
		if ra := parseRetryAfterSeconds(retryAfter); ra > delay {
			delay = ra
		}
		if !waitRetry(ctx, delay) {
			return 0, nil, ctx.Err()
		}
	}

	return 0, nil, fmt.Errorf("经过 %d 次尝试后失败: %w", maxAttempts, lastErr)
}

func waitRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

// parseRetryAfterSeconds 解析 Retry-After：支持秒数与 HTTP-date
// 两种合法格式，封顶 10s，非法/已过期返回 0。
func parseRetryAfterSeconds(value string) time.Duration {
	value = strings.TrimSpace(value)
	if sec, err := strconv.Atoi(value); err == nil {
		if sec <= 0 {
			return 0
		}
		if d := time.Duration(sec) * time.Second; d < 10*time.Second {
			return d
		}
		return 10 * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		if d > 10*time.Second {
			return 10 * time.Second
		}
		return d
	}
	return 0
}
