package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/HMuSeaB/NewsPocket/internal/parser"
)

func withNoAIRetryDelay(t *testing.T) {
	t.Helper()
	original := aiRetryDelay
	aiRetryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { aiRetryDelay = original })
}

func TestValidateBaseURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		url string
		ok  bool
	}{
		{"https://api.deepseek.com/v1", true},
		{"http://localhost:11434/v1", true},
		{"http://127.0.0.1:11434/v1", true},
		{"http://[::1]:11434/v1", true},
		{"http://api.example.com/v1", false},
		{"ftp://api.example.com/v1", false},
		{"api.example.com/v1", false},
		{"", false},
	}
	for _, c := range cases {
		err := validateBaseURL(c.url)
		if c.ok && err != nil {
			t.Errorf("validateBaseURL(%q) unexpected error: %v", c.url, err)
		}
		if !c.ok && err == nil {
			t.Errorf("validateBaseURL(%q) expected error", c.url)
		}
	}
}

func TestGenerateRejectsPlainHTTPNonLocal(t *testing.T) {
	t.Parallel()
	client := NewClientWithConfig(Config{APIKey: "k", BaseURL: "http://api.example.com/v1", Model: "m"})
	_, err := client.GenerateDailyDigest(context.Background(), []parser.NewsItem{{Title: "t", Source: "s"}})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected https-required error, got %v", err)
	}
}

func TestJevRejectsPlainHTTPNonLocalDegrades(t *testing.T) {
	t.Parallel()
	client := NewJevClient("k", "http://api.example.com/v1")
	items, err := client.BatchScoreAndCategorize(context.Background(), []parser.NewsItem{{Title: "t", Source: "s"}}, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("expected degraded passthrough, got items=%d err=%v", len(items), err)
	}
}

func TestGenerateRetriesServerErrors(t *testing.T) {
	withNoAIRetryDelay(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) < 3 {
			http.Error(w, "temporary", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(chatCompletionResponse{
			Choices: []chatCompletionChoice{{Message: chatMessage{Role: "assistant", Content: "ok digest"}}},
		})
	}))
	defer server.Close()

	client := NewClientWithConfig(Config{APIKey: "k", BaseURL: server.URL, Model: "m", Timeout: 5 * time.Second})
	digest, err := client.GenerateDailyDigest(context.Background(), []parser.NewsItem{{Title: "t", Source: "s"}})
	if err != nil {
		t.Fatalf("GenerateDailyDigest failed: %v", err)
	}
	if digest != "ok digest" || requests.Load() != 3 {
		t.Fatalf("digest=%q requests=%d", digest, requests.Load())
	}
}

func TestGenerateErrorBodyTruncated(t *testing.T) {
	withNoAIRetryDelay(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer server.Close()

	client := NewClientWithConfig(Config{APIKey: "k", BaseURL: server.URL, Model: "m", Timeout: 5 * time.Second})
	_, err := client.GenerateDailyDigest(context.Background(), []parser.NewsItem{{Title: "t", Source: "s"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if len(err.Error()) > 700 {
		t.Fatalf("error body not truncated to 512 bytes: len=%d", len(err.Error()))
	}
}

func TestGenerateRejectsOversizedResponse(t *testing.T) {
	withNoAIRetryDelay(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxAIResponseBytes+10)))
	}))
	defer server.Close()

	client := NewClientWithConfig(Config{APIKey: "k", BaseURL: server.URL, Model: "m", Timeout: 5 * time.Second})
	_, err := client.GenerateDailyDigest(context.Background(), []parser.NewsItem{{Title: "t", Source: "s"}})
	if err == nil || !strings.Contains(err.Error(), "超过大小上限") {
		t.Fatalf("expected oversized response error, got %v", err)
	}
}

func TestTruncateForErrorUTF8(t *testing.T) {
	t.Parallel()
	got := truncateForError([]byte(strings.Repeat("汉", 500)))
	if !utf8.ValidString(got) {
		t.Fatalf("truncated string is not valid UTF-8: %q", got)
	}
	if len(got) > maxErrorBodyBytes+len("…(已截断)") {
		t.Fatalf("truncated string too long: %d", len(got))
	}
}

// Retry-After 支持 HTTP-date 格式。
func TestParseRetryAfterSecondsHTTPDate(t *testing.T) {
	future := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	if d := parseRetryAfterSeconds(future); d <= 3*time.Second || d > 5*time.Second {
		t.Fatalf("HTTP-date 解析错误: %v", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := parseRetryAfterSeconds(past); d != 0 {
		t.Fatalf("已过期 HTTP-date 应返回 0，实际 %v", d)
	}
	if d := parseRetryAfterSeconds("120"); d != 10*time.Second {
		t.Fatalf("秒数应封顶 10s，实际 %v", d)
	}
}
