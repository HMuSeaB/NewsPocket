package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadString(t *testing.T, content string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sources.json")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(path)
}

// 现有默认配置（含已禁用的 script 示例源与 script_config）必须能加载。
func TestLoadDefaultSourcesJSON(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join("..", "..", "config", "sources.json"))
	if err != nil {
		t.Fatalf("默认 config/sources.json 应可加载: %v", err)
	}
	if len(cfg.Sources) == 0 {
		t.Fatal("默认配置源列表为空")
	}
}

// ai_exempt 拼错必须被发现并报错，否则豁免开关静默失效。
func TestLoadConfigRejectsAIExemptTypo(t *testing.T) {
	for _, typo := range []string{"ai_exmpt", "ai-exempt", "aiexempt", "ai_exemptt"} {
		content := `{"sources":[{"name":"S","url":"https://example.com/feed","type":"rss","` + typo + `":true}],"settings":{}}`
		_, err := loadString(t, content)
		if err == nil {
			t.Errorf("字段 %q 拼写错误应报错", typo)
		} else if !strings.Contains(err.Error(), "ai_exempt") {
			t.Errorf("字段 %q 的错误应提示 ai_exempt，实际: %v", typo, err)
		}
	}
}

// 与已知字段不近似的未知字段仅告警，不阻断加载（兼容历史/扩展字段）。
func TestLoadConfigToleratesBenignUnknownField(t *testing.T) {
	cfg, err := loadString(t, `{"sources":[{"name":"S","url":"https://example.com/feed","type":"rss","future_option":1}],"settings":{},"x_custom":true}`)
	if err != nil {
		t.Fatalf("良性未知字段不应阻断加载: %v", err)
	}
	if len(cfg.Sources) != 1 {
		t.Fatalf("源数量应为 1，实际 %d", len(cfg.Sources))
	}
}

func TestValidateRejectsBadConfigs(t *testing.T) {
	cases := map[string]string{
		"负数 settings":       `{"sources":[],"settings":{"max_items_per_source":-1}}`,
		"负数 ai max_items":   `{"sources":[],"settings":{"ai":{"max_items":-5}}}`,
		"空 name":            `{"sources":[{"name":"","url":"https://e.com/f","type":"rss"}],"settings":{}}`,
		"重名源":               `{"sources":[{"name":"S","url":"https://e.com/1","type":"rss"},{"name":"S","url":"https://e.com/2","type":"rss"}],"settings":{}}`,
		"未知 type":           `{"sources":[{"name":"S","url":"https://e.com/f","type":"atom2"}],"settings":{}}`,
		"启用源空 url":          `{"sources":[{"name":"S","url":"","type":"rss"}],"settings":{}}`,
		"json_api 缺 config": `{"sources":[{"name":"S","url":"https://e.com/api","type":"json_api"}],"settings":{}}`,
	}
	for name, content := range cases {
		if _, err := loadString(t, content); err == nil {
			t.Errorf("%s 应校验失败", name)
		}
	}
}

// 已禁用的 script 示例（空 url、无 json_config）与未启用草稿不应被拦。
func TestValidateAllowsDisabledScriptAndDrafts(t *testing.T) {
	content := `{"sources":[
		{"name":"示例脚本爬虫","type":"script","enabled":false,"url":"","script_config":{"type":"python","path":"scripts/example.py"}},
		{"name":"草稿","type":"json_api","enabled":false,"url":""}
	],"settings":{}}`
	cfg, err := loadString(t, content)
	if err != nil {
		t.Fatalf("禁用源不应校验失败: %v", err)
	}
	if len(cfg.Sources[0].ScriptConfig) == 0 {
		t.Error("script_config 应被保留而非丢弃")
	}
}
