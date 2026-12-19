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
