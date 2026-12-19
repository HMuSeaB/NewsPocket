package renderer

import (
	"strings"
	"testing"

	"github.com/HMuSeaB/NewsPocket/internal/parser"
)

func TestRenderMarkdownEscapesInjection(t *testing.T) {
	r := New()
	data := TemplateData{
		Title: "晨报", Date: "2026-12-19", TotalCount: 2, SourceCount: 1, CategoryCount: 1,
		Sections: []parser.CategorySection{{
			Index: 1, Name: "行业动态",
			Groups: []parser.SourceGroup{{
				Name: "源|名",
				Items: []parser.NewsItem{
					{
						Title:   "标题 ](https://evil.example/phish) [注入",
						Link:    "https://example.com/a b(1)",
						Time:    "08:00",
						Summary: "摘要 ](https://evil.example) 注入",
					},
					{
						Title: "正常标题",
						Link:  "javascript:alert(1)",
						Time:  "08:30",
					},
				},
			}},
		}},
		SourceStats: []SourceStat{{Name: "A|B", Count: 2, Percentage: 100}},
	}

	md := r.RenderMarkdown(data, "")

	if strings.Contains(md, "标题 ](") || strings.Contains(md, "摘要 ](") {
		t.Fatalf("markdown link injection not escaped:\n%s", md)
	}
	if !strings.Contains(md, `\](https://evil.example/phish)`) {
		t.Fatalf("expected escaped injection attempt kept as plain text:\n%s", md)
	}
	if !strings.Contains(md, `\]`) {
		t.Fatalf("expected escaped bracket in title:\n%s", md)
	}
	// 链接目标中的空格/括号被编码，正常链接仍可点击
	if !strings.Contains(md, "](https://example.com/a%20b%281%29)") {
		t.Fatalf("expected encoded link destination:\n%s", md)
	}
	if strings.Contains(md, "](javascript:") {
		t.Fatalf("javascript: link must not be rendered:\n%s", md)
	}
	if !strings.Contains(md, `| A\|B | 2 | 100% |`) {
		t.Fatalf("expected escaped pipe in stats table:\n%s", md)
	}
}
