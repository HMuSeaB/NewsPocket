package digest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
	"github.com/HMuSeaB/NewsPocket/internal/history"
)

func TestDigestBuild(t *testing.T) {
	// Mock RSS 服务
	mockRSS := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
<channel>
	<title>Test Feed</title>
	<item>
		<title>News 1</title>
		<link>https://example.com/news1?utm_source=rss</link>
		<description>Summary 1</description>
		<pubDate>` + time.Now().Format(time.RFC1123) + `</pubDate>
	</item>
</channel>
</rss>`

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.Write([]byte(mockRSS))
	}))
	defer ts.Close()

	cfg := &config.Config{
		Sources: []config.Source{
			{
				Name:     "Test Source",
				URL:      ts.URL,
				Category: "科技",
				Type:     "rss",
			},
		},
		Settings: config.Settings{
			MaxItemsPerSource: 5,
			HoursLookback:     24,
			SummaryMaxLength:  200,
		},
	}

	tempDir, err := os.MkdirTemp("", "digest_test_*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tempDir)

	histStore, err := history.OpenStore(filepath.Join(tempDir, "hist.json"), 7)
	if err != nil {
		t.Fatalf("OpenStore 失败: %v", err)
	}

	res, err := Build(context.Background(), cfg, nil, Options{
		FetchTimeout: 5 * time.Second,
		TitleSuffix:  " (测试)",
		HistoryStore: histStore,
	})
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}

	if res.TotalCount != 1 {
		t.Errorf("TotalCount 应为 1，实际为 %d", res.TotalCount)
	}
	if res.HTML == "" {
		t.Errorf("HTML 输出不能为空")
	}
	if res.Markdown == "" {
		t.Errorf("Markdown 输出不能为空")
	}
	if len(res.SourceReports) != 1 {
		t.Errorf("SourceReports 长度应为 1")
	}
	if res.SourceReports[0].Duration <= 0 {
		t.Errorf("抓取耗时应大于 0")
	}
}

// Build 只做只读去重过滤，不得在外发前把条目记录进 history：
// 否则测试模式/外发失败后条目会被当作已推送，静默丢报。
func TestDigestBuildDoesNotRecordHistory(t *testing.T) {
	mockRSS := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>T</title>
<item><title>News 1</title><link>https://example.com/n1</link>
<description>S</description><pubDate>` + time.Now().Format(time.RFC1123) + `</pubDate></item>
</channel></rss>`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(mockRSS))
	}))
	defer ts.Close()

	cfg := &config.Config{
		Sources:  []config.Source{{Name: "S", URL: ts.URL, Category: "科技", Type: "rss"}},
		Settings: config.Settings{MaxItemsPerSource: 5, HoursLookback: 24, SummaryMaxLength: 200},
	}
	histPath := filepath.Join(t.TempDir(), "hist.json")
	histStore, err := history.OpenStore(histPath, 7)
	if err != nil {
		t.Fatalf("OpenStore 失败: %v", err)
	}

	res, err := Build(context.Background(), cfg, nil, Options{FetchTimeout: 5 * time.Second, HistoryStore: histStore})
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if len(res.HistoryItems) != 1 {
		t.Fatalf("HistoryItems 应交回 1 条待记录条目，实际 %d", len(res.HistoryItems))
	}
	if _, skipped := histStore.FilterUnseen(res.HistoryItems); skipped != 0 {
		t.Errorf("Build 后条目不应已被记录（skipped=%d）", skipped)
	}
	if _, err := os.Stat(histPath); !os.IsNotExist(err) {
		t.Errorf("Build 不应落盘 history 文件，stat err=%v", err)
	}

	// 调用方在外发成功后记录：此后才应被去重。
	histStore.RecordItems(res.HistoryItems)
	if err := histStore.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	if _, skipped := histStore.FilterUnseen(res.HistoryItems); skipped != 1 {
		t.Errorf("记录后条目应被去重（skipped=%d）", skipped)
	}
}
