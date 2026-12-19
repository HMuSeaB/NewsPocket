package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
)

const testRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>t</title>
<item><title>hello</title><link>https://example.com/1</link></item>
</channel></rss>`

func TestFetchRejectsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxResponseBodyBytes+1)))
	}))
	defer server.Close()

	if _, err := fetchRSS(context.Background(), config.Source{Name: "big-rss", URL: server.URL}, server.Client(), 5*time.Second); err == nil || !strings.Contains(err.Error(), "超过大小上限") {
		t.Fatalf("expected oversized RSS error, got %v", err)
	}
	if _, err := fetchJSONAPI(context.Background(), config.Source{
		Name: "big-json", URL: server.URL, Type: "json_api",
		JSONConfig: &config.JSONConfig{ItemsPath: "items", TitleField: "title"},
	}, server.Client(), 5*time.Second); err == nil || !strings.Contains(err.Error(), "超过大小上限") {
		t.Fatalf("expected oversized JSON error, got %v", err)
	}
}

func TestFetchAllPreservesSourceOrderAndRejectsUnknownType(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(testRSS))
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(testRSS))
	}))
	defer fast.Close()

	results := New(5*time.Second).FetchAll(context.Background(), []config.Source{
		{Name: "slow", URL: slow.URL, Type: "rss"},
		{Name: "fast", URL: fast.URL, Type: "rss"},
		{Name: "mystery", URL: fast.URL, Type: "carrier-pigeon"},
		{Name: "scripty", URL: "", Type: "script"},
	})
	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}
	wantNames := []string{"slow", "fast", "mystery", "scripty"}
	for i, want := range wantNames {
		if results[i].Source.Name != want {
			t.Fatalf("result %d = %q, want %q (order must follow input)", i, results[i].Source.Name, want)
		}
	}
	if results[0].Err != nil || results[1].Err != nil {
		t.Fatalf("rss sources should succeed: %v / %v", results[0].Err, results[1].Err)
	}
	if results[2].Err == nil || !strings.Contains(results[2].Err.Error(), "未知源类型") {
		t.Fatalf("unknown type should error explicitly, got %v", results[2].Err)
	}
	if results[3].Err == nil || !strings.Contains(results[3].Err.Error(), "script") {
		t.Fatalf("script type should error explicitly, got %v", results[3].Err)
	}
}

// Retry-After 30s 不应把总预算耗尽：退避按剩余预算封顶后仍能完成重试。
func TestRetryAfterCappedByRemainingBudget(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After", "30")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	resp, err := doRequestWithRetry(ctx, server.Client(), config.Source{Name: "ra", URL: server.URL}, http.MethodGet, time.Second)
	if err != nil {
		t.Fatalf("expected success after capped backoff, got %v", err)
	}
	resp.Body.Close()
	if requests.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", requests.Load())
	}
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("backoff was not capped by remaining budget, took %v", elapsed)
	}
}

// 每次尝试独立超时：第一次挂起超时后，第二次仍有自己的完整尝试时间。
func TestPerAttemptTimeout(t *testing.T) {
	withNoRetryDelay(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			time.Sleep(300 * time.Millisecond)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := doRequestWithRetry(ctx, server.Client(), config.Source{Name: "hang", URL: server.URL}, http.MethodGet, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("expected success on second attempt, got %v", err)
	}
	resp.Body.Close()
	if requests.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", requests.Load())
	}
}
