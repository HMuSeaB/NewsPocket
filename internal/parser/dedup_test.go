package parser

import (
	"testing"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/config"
	"github.com/HMuSeaB/NewsPocket/internal/fetcher"
)

func TestCanonicalURLKey(t *testing.T) {
	t.Parallel()
	pairs := [][2]string{
		{"http://www.Example.com/a/?utm_source=rss#frag", "https://example.com/a"},
		{"https://example.com:443/a?b=2&a=1", "https://example.com/a?a=1&b=2"},
		{"http://example.com:80/a/", "https://example.com/a"},
	}
	for _, pair := range pairs {
		if CanonicalURLKey(pair[0]) != CanonicalURLKey(pair[1]) {
			t.Errorf("CanonicalURLKey(%q)=%q != CanonicalURLKey(%q)=%q",
				pair[0], CanonicalURLKey(pair[0]), pair[1], CanonicalURLKey(pair[1]))
		}
	}
	if CanonicalURLKey("https://example.com/a") == CanonicalURLKey("https://example.com/b") {
		t.Error("different paths must have different keys")
	}
	if CanonicalURLKey("") != "" {
		t.Error("empty link must have empty key")
	}
}

func TestNormalizedTitleKey(t *testing.T) {
	t.Parallel()
	if NormalizedTitleKey("Go 1.25 正式发布！") != NormalizedTitleKey("go1.25正式发布") {
		t.Error("title normalization should ignore case/space/punctuation")
	}
	if NormalizedTitleKey("快讯") != "" {
		t.Error("too-short title must not produce a second key")
	}
}

func TestParseAllDedupCanonicalAndTitle(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	p := New(200, 24)
	items := p.ParseAll([]fetcher.FetchResult{
		{
			Source: config.Source{Name: "a", Category: "test"},
			Entries: []fetcher.Entry{
				{Title: "第一条新闻标题", Link: "http://www.example.com/a/?utm_source=rss#x", Published: now},
				{Title: "第二条新闻标题", Link: "https://example.com/b", Published: now},
			},
		},
		{
			Source: config.Source{Name: "b", Category: "test"},
			Entries: []fetcher.Entry{
				// 链接规范化后与第一条相同（标题不同也应去重）
				{Title: "完全不同的标题啊", Link: "https://example.com/a", Published: now},
				// 标题归一化后与第二条相同（链接不同也应去重）
				{Title: "第二条新闻标题！", Link: "https://other.example/c", Published: now},
			},
		},
	}, 10)
	if len(items) != 2 {
		t.Fatalf("expected 2 items after canonical+title dedup, got %d: %+v", len(items), items)
	}
}

func TestParseAllFutureAndZeroTimeStableOrder(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	p := New(200, 24)
	items := p.ParseAll([]fetcher.FetchResult{
		{
			Source: config.Source{Name: "hot", Category: "test"},
			Entries: []fetcher.Entry{
				{Title: "热榜第一名条目", Link: "https://example.com/1"}, // 零值时间
				{Title: "热榜第二名条目", Link: "https://example.com/2"},
				{Title: "热榜第三名条目", Link: "https://example.com/3"},
				{Title: "未来时间脏数据", Link: "https://example.com/4", Published: now.Add(2 * time.Hour)},
				{Title: "稍后发布的条目", Link: "https://example.com/5", Published: now.Add(30 * time.Minute)},
			},
		},
	}, 10)

	titles := make([]string, len(items))
	for i, item := range items {
		titles[i] = item.Title
		if item.Title == "未来时间脏数据" {
			t.Fatal("future item beyond skew tolerance must be dropped")
		}
	}
	// 有时间的在前，零值时间条目保持热榜相对顺序
	want := []string{"稍后发布的条目", "热榜第一名条目", "热榜第二名条目", "热榜第三名条目"}
	if len(titles) != len(want) {
		t.Fatalf("titles=%v want=%v", titles, want)
	}
	for i := range want {
		if titles[i] != want[i] {
			t.Fatalf("titles=%v want=%v", titles, want)
		}
	}
}
