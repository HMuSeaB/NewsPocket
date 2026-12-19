package digest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
	"github.com/HMuSeaB/NewsPocket/internal/history"
)

// 全是旧闻时保底保留条目，但不得刷新历史时间戳，否则条目永不解禁。
func TestBuildFallbackDoesNotRefreshHistory(t *testing.T) {
	mockRSS := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Test Feed</title>
<item><title>News 1</title><link>https://example.com/news1</link>
<description>Summary 1</description>
<pubDate>` + time.Now().Format(time.RFC1123) + `</pubDate></item>
</channel></rss>`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(mockRSS))
	}))
	defer ts.Close()

	cfg := &config.Config{
		Sources: []config.Source{
			{Name: "Test Source", URL: ts.URL, Category: "科技", Type: "rss"},
		},
		Settings: config.Settings{MaxItemsPerSource: 5, HoursLookback: 24, SummaryMaxLength: 200},
	}
	histStore, err := history.OpenStore(filepath.Join(t.TempDir(), "hist.json"), 7)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	opts := Options{FetchTimeout: 5 * time.Second, HistoryStore: histStore}

	first, err := Build(context.Background(), cfg, nil, opts)
	if err != nil {
		t.Fatalf("first Build: %v", err)
	}
	if len(first.HistoryItems) == 0 {
		t.Fatal("first build should return HistoryItems for caller to record after delivery")
	}
	// 模拟调用方外发成功后记录
	histStore.RecordItems(first.HistoryItems)
	if len(histStore.Records) == 0 {
		t.Fatal("recording HistoryItems should populate history")
	}

	// 把记录时间拨回 6 天前（仍在 7 天保留期内）
	old := time.Now().Add(-6 * 24 * time.Hour).Unix()
	for k := range histStore.Records {
		histStore.Records[k] = old
	}

	res, err := Build(context.Background(), cfg, nil, opts)
	if err != nil {
		t.Fatalf("fallback Build: %v", err)
	}
	if res.TotalCount != 1 {
		t.Fatalf("fallback should keep the item, TotalCount=%d", res.TotalCount)
	}
	if len(res.HistoryItems) != 0 {
		t.Fatalf("fallback must not return HistoryItems (would refresh timestamps), got %d", len(res.HistoryItems))
	}
	for k, ts := range histStore.Records {
		if ts != old {
			t.Fatalf("fallback refreshed history timestamp for %s: %d -> %d", k, old, ts)
		}
	}
}
