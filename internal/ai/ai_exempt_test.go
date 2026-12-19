package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HMuSeaB/NewsPocket/internal/parser"
)

// 豁免源条目不得出现在 AI 要闻速读的请求上下文中。
func TestGenerateDailyDigestExcludesAIExemptItems(t *testing.T) {
	t.Parallel()

	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		resp := chatCompletionResponse{
			Choices: []chatCompletionChoice{
				{Message: chatMessage{Role: "assistant", Content: "1. **** 内容。"}},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewClientWithConfig(Config{
		APIKey:  "test-key",
		BaseURL: server.URL,
		Model:   "test-model",
	})
	items := []parser.NewsItem{
		{Title: "普通条目标题", Source: "普通源", Summary: "普通摘要"},
		{Title: "豁免条目标题XYZ", Source: "豁免源", Summary: "豁免摘要XYZ", AIExempt: true},
	}
	if _, err := client.GenerateDailyDigest(context.Background(), items); err != nil {
		t.Fatalf("GenerateDailyDigest error: %v", err)
	}
	if strings.Contains(captured, "豁免条目标题XYZ") || strings.Contains(captured, "豁免摘要XYZ") {
		t.Fatalf("exempt item leaked into AI digest request: %s", captured)
	}
	if !strings.Contains(captured, "普通条目标题") {
		t.Fatalf("normal item missing from AI digest request: %s", captured)
	}
}

// 全部条目都豁免时不发起 AI 请求。
func TestGenerateDailyDigestAllExemptSkipsRequest(t *testing.T) {
	t.Parallel()

	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewClientWithConfig(Config{APIKey: "test-key", BaseURL: server.URL, Model: "m"})
	digest, err := client.GenerateDailyDigest(context.Background(), []parser.NewsItem{
		{Title: "豁免", Source: "豁免源", AIExempt: true},
	})
	if err != nil || digest != "" || called {
		t.Fatalf("expected no request and empty digest, got digest=%q err=%v called=%v", digest, err, called)
	}
}

// 豁免源条目不得出现在 Jev 请求中，且原样保留在结果里。
func TestJevBatchExcludesAIExemptItems(t *testing.T) {
	t.Parallel()

	var captured string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = string(body)
		resp := JevSystemOneResponse{
			Answers: map[string]JevAnswer{
				"score_0": {Type: "score", Value: 4.5},
				"cat_0":   {Type: "choice", Value: "💼 行业洞察 / 商业观察"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewJevClient("test-key", server.URL)
	items := []parser.NewsItem{
		{Title: "普通条目", Source: "普通源", Summary: "普通摘要"},
		{Title: "豁免条目XYZ", Source: "豁免源", Summary: "豁免摘要XYZ", AIExempt: true},
	}
	result, err := client.BatchScoreAndCategorize(context.Background(), items, "prefs")
	if err != nil {
		t.Fatalf("BatchScoreAndCategorize error: %v", err)
	}
	if strings.Contains(captured, "豁免条目XYZ") || strings.Contains(captured, "豁免摘要XYZ") {
		t.Fatalf("exempt item leaked into Jev request: %s", captured)
	}
	if len(result) != 2 {
		t.Fatalf("expected both items retained, got %d", len(result))
	}
	var exempt *parser.NewsItem
	for i := range result {
		if result[i].AIExempt {
			exempt = &result[i]
		}
	}
	if exempt == nil || exempt.Score != 0 || exempt.JevCategory != "" {
		t.Fatalf("exempt item should be unscored and uncategorized, got %+v", exempt)
	}
}

// 重排序过滤不得丢弃豁免条目（无分数也不被阈值/TopN 截断）。
func TestRerankAndFilterRetainsAIExemptItems(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := JevSystemOneResponse{
			Answers: map[string]JevAnswer{
				"score_0": {Type: "score", Value: 4.9},
				"cat_0":   {Type: "choice", Value: "💼 行业洞察 / 商业观察"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	reranker := NewJevReranker(NewJevClient("test-key", server.URL))
	items := []parser.NewsItem{
		{Title: "普通条目", Source: "普通源"},
		{Title: "豁免条目", Source: "豁免源", AIExempt: true},
	}
	result, err := reranker.RerankAndFilter(context.Background(), items, 1, "prefs")
	if err != nil {
		t.Fatalf("RerankAndFilter error: %v", err)
	}
	found := false
	for _, item := range result {
		if item.AIExempt && item.Title == "豁免条目" {
			found = true
		}
	}
	if !found {
		t.Fatalf("exempt item dropped by rerank filter, result=%+v", result)
	}
}
