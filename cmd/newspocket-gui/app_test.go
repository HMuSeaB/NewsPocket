package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportAndExportOPML(t *testing.T) {
	// 创建临时 sources.json
	tempDir := t.TempDir()
	tempConfigPath := filepath.Join(tempDir, "sources.json")
	if err := os.WriteFile(tempConfigPath, []byte(`{"sources":[]}`), 0644); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}

	app := &App{
		configPath: tempConfigPath,
	}

	sampleOPML := `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <head><title>Test Feeds</title></head>
  <body>
    <outline text="科技博客" title="科技博客">
      <outline type="rss" text="Simon Willison" title="Simon Willison" xmlUrl="https://simonwillison.net/atom/everything/" htmlUrl="https://simonwillison.net"/>
      <outline type="rss" text="Jeff Geerling" title="Jeff Geerling" xmlUrl="https://www.jeffgeerling.com/blog.xml" htmlUrl="https://jeffgeerling.com"/>
    </outline>
  </body>
</opml>`

	importedCount, err := app.ImportOPML(sampleOPML)
	if err != nil {
		t.Fatalf("ImportOPML failed: %v", err)
	}
	if importedCount != 2 {
		t.Fatalf("expected 2 imported feeds, got %d", importedCount)
	}

	// 再次导入相同的 OPML，验证去重能力
	reimportedCount, err := app.ImportOPML(sampleOPML)
	if err != nil {
		t.Fatalf("Second ImportOPML failed: %v", err)
	}
	if reimportedCount != 0 {
		t.Fatalf("expected 0 re-imported feeds due to deduplication, got %d", reimportedCount)
	}

	// 验证导出 OPML
	exportedOPML, err := app.ExportOPML("")
	if err != nil {
		t.Fatalf("ExportOPML failed: %v", err)
	}

	if !strings.Contains(exportedOPML, "https://simonwillison.net/atom/everything/") {
		t.Errorf("exported OPML missing feed URL")
	}
	if !strings.Contains(exportedOPML, "科技博客") {
		t.Errorf("exported OPML missing category outline")
	}
}

const sampleOPMLForMerge = `<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0"><head><title>T</title></head><body>
<outline type="rss" text="New Feed" title="New Feed" xmlUrl="https://example.com/feed.xml"/>
</body></opml>`

// 现有配置损坏时导入必须报错且不覆盖原文件。
func TestImportOPMLRejectsCorruptConfig(t *testing.T) {
	tempConfigPath := filepath.Join(t.TempDir(), "sources.json")
	corrupt := []byte(`{"sources":[{"name":"x",]}`)
	if err := os.WriteFile(tempConfigPath, corrupt, 0644); err != nil {
		t.Fatal(err)
	}
	app := &App{configPath: tempConfigPath}
	if _, err := app.ImportOPML(sampleOPMLForMerge); err == nil {
		t.Fatal("现有配置损坏时应返回错误")
	}
	after, err := os.ReadFile(tempConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(corrupt) {
		t.Errorf("损坏的原文件不应被覆盖，实际内容: %s", after)
	}
}

// 合并须保留未知字段（script_config、顶层扩展）且不把未设置的 enabled 写成 null。
func TestImportOPMLPreservesUnknownFields(t *testing.T) {
	tempConfigPath := filepath.Join(t.TempDir(), "sources.json")
	existing := `{
  "x_custom_top": {"keep": true},
  "sources": [
    {"name": "示例脚本爬虫", "type": "script", "enabled": false, "url": "",
     "script_config": {"type": "python", "path": "scripts/example.py"}},
    {"name": "No Enabled", "type": "rss", "url": "https://example.org/rss"}
  ],
  "settings": {"max_items_per_source": 5}
}`
	if err := os.WriteFile(tempConfigPath, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}
	app := &App{configPath: tempConfigPath}
	added, err := app.ImportOPML(sampleOPMLForMerge)
	if err != nil {
		t.Fatalf("ImportOPML failed: %v", err)
	}
	if added != 1 {
		t.Fatalf("expected 1 imported feed, got %d", added)
	}
	merged, err := os.ReadFile(tempConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"script_config", "scripts/example.py", "x_custom_top", "https://example.com/feed.xml"} {
		if !strings.Contains(string(merged), want) {
			t.Errorf("合并结果应保留 %q，实际: %s", want, merged)
		}
	}
	if strings.Contains(string(merged), `"enabled": null`) || strings.Contains(string(merged), `"enabled":null`) {
		t.Errorf("未设置的 enabled 不应被写成 null，实际: %s", merged)
	}
}
