package parser

import (
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
	"github.com/HMuSeaB/NewsPocket/internal/fetcher"
)

func TestParseAllFiltersOldJSONAPIItemsWhenTimeExists(t *testing.T) {
	t.Parallel()

	p := New(200, 24)
	items := p.ParseAll([]fetcher.FetchResult{
		{
			Source: config.Source{Name: "json-source", Category: "test"},
			Entries: []fetcher.Entry{
				{
					Title:      "stale",
					SourceType: "json_api",
					Published:  time.Now().UTC().Add(-48 * time.Hour),
				},
			},
		},
	}, 10)

	if len(items) != 0 {
		t.Fatalf("expected stale JSON API item to be filtered, got %d items", len(items))
	}
}

func TestParseAllKeepsJSONAPIItemsWithoutTime(t *testing.T) {
	t.Parallel()

	p := New(200, 24)
	items := p.ParseAll([]fetcher.FetchResult{
		{
			Source: config.Source{Name: "json-source", Category: "test"},
			Entries: []fetcher.Entry{
				{
					Title:      "timeless",
					SourceType: "json_api",
				},
			},
		},
	}, 10)

	if len(items) != 1 {
		t.Fatalf("expected timeless JSON API item to remain included, got %d items", len(items))
	}
}

// 豁免源条目带 AIExempt 标记且摘要不被截断改写。
func TestParseAllAIExemptKeepsSummaryAndFlag(t *testing.T) {
	t.Parallel()

	longSummary := "这是一段发布方提供的原始摘录，应当完整保留不被截断改写，哪怕它超过了全局摘要长度上限设置。"
	p := New(10, 24)
	items := p.ParseAll([]fetcher.FetchResult{
		{
			Source: config.Source{Name: "豁免源", Category: "科技生活", AIExempt: true},
			Entries: []fetcher.Entry{
				{
					Title:      "原标题",
					Summary:    longSummary,
					Link:       "https://example.com/a",
					SourceType: "rss",
					Published:  time.Now().UTC(),
				},
			},
		},
		{
			Source: config.Source{Name: "普通源", Category: "科技生活"},
			Entries: []fetcher.Entry{
				{
					Title:      "普通标题",
					Summary:    longSummary,
					Link:       "https://example.com/b",
					SourceType: "rss",
					Published:  time.Now().UTC(),
				},
			},
		},
	}, 10)

	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	for _, item := range items {
		if item.Source == "豁免源" {
			if !item.AIExempt {
				t.Fatal("exempt source item missing AIExempt flag")
			}
			if item.Summary != longSummary {
				t.Fatalf("exempt summary was rewritten/truncated: %q", item.Summary)
			}
		} else if item.AIExempt {
			t.Fatal("normal source item should not be AIExempt")
		}
	}
}
