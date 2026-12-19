package fetcher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
)

func withNoRetryDelay(t *testing.T) {
	t.Helper()

	original := retryDelay
	retryDelay = func(int) time.Duration {
		return 0
	}
	t.Cleanup(func() {
		retryDelay = original
	})
}

func TestDoRequestWithRetryRetriesServerErrors(t *testing.T) {
	withNoRetryDelay(t)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests < 3 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	resp, err := doRequestWithRetry(context.Background(), server.Client(), config.Source{
		Name: "retry-5xx",
		URL:  server.URL,
	}, http.MethodGet, 5*time.Second)
	if err != nil {
		t.Fatalf("doRequestWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()

	if requests != 3 {
		t.Fatalf("expected 3 requests, got %d", requests)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 response, got %d", resp.StatusCode)
	}
}

func TestDoRequestWithRetryDoesNotRetryClientErrors(t *testing.T) {
	withNoRetryDelay(t)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "missing", http.StatusNotFound)
	}))
	defer server.Close()

	resp, err := doRequestWithRetry(context.Background(), server.Client(), config.Source{
		Name: "no-retry-4xx",
		URL:  server.URL,
	}, http.MethodGet, 5*time.Second)
	if err != nil {
		t.Fatalf("doRequestWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()

	if requests != 1 {
		t.Fatalf("expected 1 request, got %d", requests)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 response, got %d", resp.StatusCode)
	}
}

func TestDoRequestWithRetryRetriesRateLimit(t *testing.T) {
	withNoRetryDelay(t)

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			// 不设置 Retry-After 时走默认退避（测试中已被置零）
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	resp, err := doRequestWithRetry(context.Background(), server.Client(), config.Source{
		Name: "retry-429",
		URL:  server.URL,
	}, http.MethodGet, 5*time.Second)
	if err != nil {
		t.Fatalf("doRequestWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()

	if requests != 2 {
		t.Fatalf("expected 2 requests, got %d", requests)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 response, got %d", resp.StatusCode)
	}
}

// POST 仅在 429 时重试，且重试须完整重放请求体。
func TestDoRequestWithRetryReplaysPostBody(t *testing.T) {
	withNoRetryDelay(t)

	wantBody := `{"hello":"world"}`
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST request, got %s", r.Method)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		bodies = append(bodies, string(body))

		if len(bodies) == 1 {
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	body, err := json.Marshal(map[string]string{"hello": "world"})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}

	resp, err := doRequestWithRetry(context.Background(), server.Client(), config.Source{
		Name: "post-replay",
		URL:  server.URL,
		Body: body,
	}, http.MethodPost, 5*time.Second)
	if err != nil {
		t.Fatalf("doRequestWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()

	if len(bodies) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(bodies))
	}
	for i, got := range bodies {
		if got != wantBody {
			t.Fatalf("request %d body = %q, want %q", i+1, got, wantBody)
		}
	}
}

// POST 请求体可能有副作用：5xx 不重放，只有 429（明确未处理）才重试。
func TestDoRequestWithRetryPostOnlyRetries429(t *testing.T) {
	withNoRetryDelay(t)
	src := func(url string) config.Source {
		return config.Source{Name: "post", URL: url, Body: json.RawMessage(`{"q":1}`)}
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	if _, err := doRequestWithRetry(context.Background(), server.Client(), src(server.URL), http.MethodPost, 5*time.Second); err == nil {
		t.Fatal("POST 500 应返回 error")
	}
	if requests != 1 {
		t.Fatalf("POST 5xx 不应重放，实际 %d 次请求", requests)
	}

	requests = 0
	server429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server429.Close()
	resp, err := doRequestWithRetry(context.Background(), server429.Client(), src(server429.URL), http.MethodPost, 5*time.Second)
	if err != nil {
		t.Fatalf("POST 429 重试应成功: %v", err)
	}
	resp.Body.Close()
	if requests != 2 {
		t.Fatalf("POST 429 应重试一次，实际 %d 次请求", requests)
	}
}

// Retry-After 支持 HTTP-date 格式。
func TestParseRetryAfterHTTPDate(t *testing.T) {
	future := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(future); d <= 3*time.Second || d > 5*time.Second {
		t.Fatalf("HTTP-date 解析错误: %v", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := parseRetryAfter(past); d != 0 {
		t.Fatalf("已过期 HTTP-date 应返回 0，实际 %v", d)
	}
	if d := parseRetryAfter("120"); d != 30*time.Second {
		t.Fatalf("秒数应封顶 30s，实际 %v", d)
	}
}
