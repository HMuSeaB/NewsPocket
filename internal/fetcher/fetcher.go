// Package fetcher 负责并发抓取所有新闻源。
// 统一 RSS 和 JSON API 两种源类型的抓取结果为 Entry 格式。
package fetcher

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
)

// Entry 统一的新闻条目格式，所有源类型（RSS/JSON API）转换为此结构
type Entry struct {
	Title      string         `json:"title"`
	Link       string         `json:"link"`
	Summary    string         `json:"summary"`
	Published  time.Time      `json:"published"`
	SourceType string         `json:"source_type"`        // "rss" | "json_api"
	RawData    map[string]any `json:"raw_data,omitempty"` // 调试用原始数据
}

// FetchResult 单个源的抓取结果
type FetchResult struct {
	Source    config.Source
	Entries   []Entry
	FetchedAt time.Time
	Duration  time.Duration
	Err       error
}

// Fetcher 并发抓取编排器
type Fetcher struct {
	client  *http.Client
	timeout time.Duration
}

// maxResponseBodyBytes 单个源响应体大小上限，超限直接报错，
// 防止异常/恶意源用超大响应打爆内存。
const maxResponseBodyBytes = 10 << 20 // 10MB

// readLimitedBody 读取响应体并强制大小上限（多读 1 字节以判定超限）。
func readLimitedBody(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBodyBytes {
		return nil, fmt.Errorf("响应体超过大小上限 %d 字节", maxResponseBodyBytes)
	}
	return data, nil
}

// totalBudget 单个源的总预算上限：3 次尝试各一份单次超时，
// 再加退避余量（含 Retry-After 封顶 30s）。单次尝试与总预算
// 分开计时，避免退避吃掉后续尝试的时间。
func (f *Fetcher) totalBudget() time.Duration {
	return 3*f.timeout + 40*time.Second
}

// New 创建抓取器实例。timeout 为单次尝试的超时；
// 单个源的总预算见 totalBudget。
func New(timeout time.Duration) *Fetcher {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Fetcher{
		client: &http.Client{
			Timeout: timeout + 5*time.Second, // 比单次尝试 context 稍长，优先让 context 控制
		},
		timeout: timeout,
	}
}

// defaultHeaders 返回默认请求头
var defaultHeaders = map[string]string{
	"User-Agent":      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	"Accept":          "application/json, application/rss+xml, application/xml, text/xml, */*",
	"Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
}

var retryDelay = func(attempt int) time.Duration {
	return time.Duration(attempt+1) * 2 * time.Second
}

// applyHeaders 设置默认 headers 并覆盖为自定义 headers
func applyHeaders(req *http.Request, custom map[string]string) {
	for k, v := range defaultHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range custom {
		req.Header.Set(k, v)
	}
}

// FetchAll 并发抓取所有启用的源。
// 返回与传入源一一对应的结果列表（顺序与传入一致，不随完成先后漂移）：
// 失败的源以 Err 字段标记失败原因，成功的源 Err 为 nil（即使条目数为 0）。
func (f *Fetcher) FetchAll(ctx context.Context, sources []config.Source) []FetchResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(sources) == 0 {
		slog.Warn("没有配置任何源")
		return nil
	}

	slog.Info("开始并发抓取", "count", len(sources))

	var wg sync.WaitGroup
	// 按源下标预分配，每个 goroutine 只写自己的槽位，无需加锁
	results := make([]FetchResult, len(sources))

	// 使用 Channel 信号量限制全局并发数，防止触发反爬或协程风暴
	sem := make(chan struct{}, 15)

	for i, src := range sources {
		wg.Add(1)
		sem <- struct{}{} // 阻塞获取信号量

		go func(idx int, s config.Source) {
			defer wg.Done()
			defer func() { <-sem }() // 释放信号量

			start := time.Now()
			// 总预算 context：3 次尝试 + 退避共用这一上限，
			// 每次尝试另有独立的单次超时（见 doRequestWithRetry）
			srcCtx, cancel := context.WithTimeout(ctx, f.totalBudget())
			defer cancel()

			result, err := f.fetchOne(srcCtx, s)
			dur := time.Since(start)

			if err != nil {
				slog.Error("抓取失败", "source", s.Name, "duration", dur, "error", err)
				results[idx] = FetchResult{Source: s, Duration: dur, Err: err}
				return
			}
			result.Duration = dur
			results[idx] = *result
		}(i, src)
	}

	wg.Wait()

	failed := 0
	for _, r := range results {
		if r.Err != nil {
			failed++
		}
	}

	slog.Info("抓取完成",
		"success", len(results)-failed,
		"failed", failed,
	)

	return results
}

// fetchOne 按源类型分发抓取。未知 type 显式报错，不再静默按 RSS 处理；
// script 类型尚未实现，返回明确的不支持错误（计入失败源，不影响其他源）。
// 空 type 兼容旧配置，按 rss 处理。
func (f *Fetcher) fetchOne(ctx context.Context, s config.Source) (*FetchResult, error) {
	switch strings.ToLower(strings.TrimSpace(s.Type)) {
	case "json_api":
		return fetchJSONAPI(ctx, s, f.client, f.timeout)
	case "rss", "":
		return fetchRSS(ctx, s, f.client, f.timeout)
	case "script":
		return nil, fmt.Errorf("源类型 script 尚未实现，暂不支持抓取")
	default:
		return nil, fmt.Errorf("未知源类型 %q（支持 rss / json_api）", s.Type)
	}
}

// FetchSingle 抓取单个源（GUI 测试用）
func (f *Fetcher) FetchSingle(ctx context.Context, source config.Source) (*FetchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	srcCtx, cancel := context.WithTimeout(ctx, f.totalBudget())
	defer cancel()

	res, err := f.fetchOne(srcCtx, source)
	if res != nil {
		res.Duration = time.Since(start)
	}
	return res, err
}

// cancelReadCloser 在 Body 关闭时取消单次尝试的 context，
// 使尝试超时覆盖响应体读取阶段，又不在返回响应时提前取消。
type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// doRequestWithRetry 包装 HTTP 请求，提供指数退避的自动重试机制。
// ctx 为单个源的总预算；每次尝试另套独立的 attemptTimeout context，
// 退避时长按总预算剩余量封顶（至少给下一次尝试留出时间），
// 避免 Retry-After 等长退避把总预算耗尽后必然超时。
func doRequestWithRetry(ctx context.Context, client *http.Client, source config.Source, method string, attemptTimeout time.Duration) (*http.Response, error) {
	var err error
	maxRetries := 3

	for i := 0; i < maxRetries; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var bodyReader io.Reader
		if len(source.Body) > 0 {
			bodyReader = bytes.NewReader(source.Body)
		}

		attemptCtx := ctx
		var cancel context.CancelFunc
		if attemptTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, attemptTimeout)
		} else {
			cancel = func() {}
		}

		req, reqErr := http.NewRequestWithContext(attemptCtx, method, source.URL, bodyReader)
		if reqErr != nil {
			cancel()
			return nil, fmt.Errorf("创建请求失败: %w", reqErr)
		}

		if method == http.MethodPost && len(source.Body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		applyHeaders(req, source.Headers)

		resp, doErr := client.Do(req)
		err = doErr

		// 成功、明确的 4xx 错误则不再重试；429 限流与 5xx 例外，需退避重试。
		// Body 关闭时才取消本次尝试 context，保证读取阶段仍受单次超时约束。
		if err == nil && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
			return resp, nil
		}
		cancel()

		// POST 请求体可能有副作用：除 429（服务端明确限流、未处理）外
		// 不重放——网络错误/5xx 时远端可能已处理，重试会重复触发。
		if method == http.MethodPost && (err != nil || resp.StatusCode != http.StatusTooManyRequests) {
			if resp != nil {
				resp.Body.Close()
			}
			break
		}

		if i == maxRetries-1 {
			if resp != nil {
				resp.Body.Close()
			}
			break
		}

		if err != nil {
			slog.Warn("请求异常准备重试", "source", source.Name, "retry", i+1, "error", err)
		} else {
			slog.Warn("请求返回异常状态码准备重试", "source", source.Name, "retry", i+1, "status", resp.Status)
		}

		// 429 时优先遵循服务端的 Retry-After 指示（封顶 30s）
		delay := retryDelay(i)
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			if ra := parseRetryAfter(resp.Header.Get("Retry-After")); ra > 0 {
				delay = ra
			}
		}
		if resp != nil {
			resp.Body.Close()
		}

		// 退避按总预算剩余量封顶：至少给下一次尝试留 min(单次超时, 5s)，
		// 剩余不足时不再等待、直接进入下一次尝试（或由 ctx 终止）。
		if deadline, ok := ctx.Deadline(); ok {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return nil, ctx.Err()
			}
			reserve := attemptTimeout
			if reserve <= 0 || reserve > 5*time.Second {
				reserve = 5 * time.Second
			}
			if maxDelay := remaining - reserve; delay > maxDelay {
				delay = maxDelay
			}
			if delay < 0 {
				delay = 0
			}
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}

	if err != nil {
		return nil, fmt.Errorf("经过 %d 次重试后失败: %w", maxRetries, err)
	}
	return nil, fmt.Errorf("经过 %d 次重试后仍然失败 (可能由于 5xx 或 429 状态码)", maxRetries)
}

// parseRetryAfter 解析 Retry-After 响应头：支持秒数与 HTTP-date
// 两种合法格式，封顶 30s，非法/已过期/缺失返回 0。
func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if sec, err := strconv.Atoi(value); err == nil {
		if sec <= 0 {
			return 0
		}
		if d := time.Duration(sec) * time.Second; d < 30*time.Second {
			return d
		}
		return 30 * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		if d > 30*time.Second {
			return 30 * time.Second
		}
		return d
	}
	return 0
}
