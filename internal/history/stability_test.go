package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/parser"
)

// records 为 null 的历史文件不应让 RecordItems panic。
func TestOpenStoreNullRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"records":null}`), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, err := OpenStore(path, 7)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	item := parser.NewsItem{Title: "一条新闻标题", Link: "https://example.com/a"}
	store.RecordItems([]parser.NewsItem{item}) // 不应 panic
	if !store.IsSeen(item) {
		t.Fatal("recorded item should be seen")
	}
}

// 升级前落盘的旧键记录仍应命中；新双键（规范化链接/标题）也应命中。
func TestHistoryLegacyAndCanonicalKeys(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "legacy.json")
	legacy := map[string]any{
		"version": 1,
		"records": map[string]int64{
			computeHash("https://example.com/a", "旧标题"): time.Now().Unix(),
		},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(legacyPath, data, 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, err := OpenStore(legacyPath, 7)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if !store.IsSeen(parser.NewsItem{Title: "新标题也一样", Link: "https://example.com/a"}) {
		t.Fatal("legacy record should still be seen")
	}

	// 新双键：记录后，链接变体与同标题不同链接都应命中
	store.RecordItems([]parser.NewsItem{{Title: "重大新闻发布", Link: "https://example.com/b"}})
	if !store.IsSeen(parser.NewsItem{Title: "别的标题内容", Link: "http://www.example.com/b/?utm_source=rss#frag"}) {
		t.Fatal("canonical link variant should be seen")
	}
	if !store.IsSeen(parser.NewsItem{Title: "重大新闻发布！", Link: "https://other.example/c"}) {
		t.Fatal("normalized title match should be seen")
	}
	if store.IsSeen(parser.NewsItem{Title: "从未出现过的新闻", Link: "https://example.com/z"}) {
		t.Fatal("unseen item reported as seen")
	}
}
