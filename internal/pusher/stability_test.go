package pusher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTruncateUTF8(t *testing.T) {
	t.Parallel()
	got := truncateUTF8Bytes(strings.Repeat("汉", 2000), 3800)
	if !utf8.ValidString(got) {
		t.Fatal("truncated content is not valid UTF-8")
	}
	if len(got) > 3800 {
		t.Fatalf("truncated content too long: %d bytes", len(got))
	}
	gotRunes := truncateRunes(strings.Repeat("汉", 5000), 4000)
	if utf8.RuneCountInString(gotRunes) != 4000 || !utf8.ValidString(gotRunes) {
		t.Fatalf("rune truncation wrong: %d runes", utf8.RuneCountInString(gotRunes))
	}
}

func TestWeComTruncationKeepsValidUTF8(t *testing.T) {
	var received []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	p := New([]Config{{Type: ChannelWeCom, URL: server.URL}})
	results := p.PushAll(context.Background(), Payload{
		Title:    "t",
		Markdown: strings.Repeat("汉", 2000), // 6000 字节
	})
	if err := results[ChannelWeCom]; err != nil {
		t.Fatalf("push failed: %v", err)
	}
	var parsed struct {
		Markdown struct {
			Content string `json:"content"`
		} `json:"markdown"`
	}
	if err := json.Unmarshal(received, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !utf8.ValidString(parsed.Markdown.Content) {
		t.Fatal("wecom content is not valid UTF-8")
	}
	if !strings.Contains(parsed.Markdown.Content, "已截断") {
		t.Fatal("expected truncation notice")
	}
}

func withNoPushRetryDelay(t *testing.T) {
	t.Helper()
	original := pushRetryDelay
	pushRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { pushRetryDelay = original })
}

func TestPushRetriesServerErrorsButNotClientErrors(t *testing.T) {
	withNoPushRetryDelay(t)

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	p := New([]Config{{Type: ChannelWebhook, URL: server.URL}})
	if err := p.PushAll(context.Background(), Payload{Title: "t"})[ChannelWebhook]; err != nil {
		t.Fatalf("expected success after retry, got %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", requests.Load())
	}

	var badRequests atomic.Int32
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badRequests.Add(1)
		http.Error(w, "bad", http.StatusBadRequest)
	}))
	defer badServer.Close()

	p = New([]Config{{Type: ChannelWebhook, URL: badServer.URL}})
	if err := p.PushAll(context.Background(), Payload{Title: "t"})[ChannelWebhook]; err == nil {
		t.Fatal("expected error on 400")
	}
	if badRequests.Load() != 1 {
		t.Fatalf("4xx must not retry, got %d requests", badRequests.Load())
	}
}

// 网络错误不重试（无幂等键，避免重复投递）：服务端直接断开连接时只请求一次。
func TestPushDoesNotRetryNetworkErrors(t *testing.T) {
	withNoPushRetryDelay(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer server.Close()

	p := New([]Config{{Type: ChannelWebhook, URL: server.URL}})
	if err := p.PushAll(context.Background(), Payload{Title: "t"})[ChannelWebhook]; err == nil {
		t.Fatal("连接断开应返回 error")
	}
	if requests.Load() != 1 {
		t.Fatalf("网络错误不应重试，实际 %d 次请求", requests.Load())
	}
}

// Retry-After 支持 HTTP-date 格式。
func TestParsePushRetryAfterHTTPDate(t *testing.T) {
	future := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	if d := parsePushRetryAfter(future); d <= 3*time.Second || d > 5*time.Second {
		t.Fatalf("HTTP-date 解析错误: %v", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := parsePushRetryAfter(past); d != 0 {
		t.Fatalf("已过期 HTTP-date 应返回 0，实际 %v", d)
	}
	if d := parsePushRetryAfter("120"); d != 10*time.Second {
		t.Fatalf("秒数应封顶 10s，实际 %v", d)
	}
}
