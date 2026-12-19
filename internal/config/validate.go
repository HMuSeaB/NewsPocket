package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

// 已知字段集合，用于未知字段检测。各层级与结构体 json tag 保持一致。
var (
	knownRootFields     = []string{"sources", "settings"}
	knownSettingsFields = []string{"max_items_per_source", "hours_lookback", "summary_max_length", "ai"}
	knownAIFields       = []string{"enabled", "api_key", "base_url", "model", "prompt", "timeout_seconds", "max_items"}
	knownSourceFields   = []string{
		"name", "url", "category", "type", "enabled", "collapsed", "ai_exempt",
		"comment", "method", "headers", "body", "json_config", "script_config",
	}
	knownJSONConfigFields = []string{
		"items_path", "title_field", "link_field", "link_template",
		"summary_field", "time_field", "time_zone",
	}
	// knownSourceTypes 已知源类型。script 为历史预留类型（默认配置含一个
	// 已禁用的示例），fetcher 尚不支持、会按 RSS 处理，启用时告警而非报错，
	// 以免现有默认配置无法加载。
	knownSourceTypes = map[string]bool{"": true, "rss": true, "json_api": true, "script": true}
)

// Validate 校验配置的语义合法性：负数 settings、空/重名源名、未知 type、
// 启用源缺 url、启用的 json_api 源缺 json_config。
// 未启用源不要求 url / json_config（允许保留未完成的草稿与 script 示例）。
func (c *Config) Validate() error {
	s := c.Settings
	if s.MaxItemsPerSource < 0 || s.HoursLookback < 0 || s.SummaryMaxLength < 0 {
		return fmt.Errorf("settings 数值不能为负数: max_items_per_source=%d hours_lookback=%d summary_max_length=%d",
			s.MaxItemsPerSource, s.HoursLookback, s.SummaryMaxLength)
	}
	if s.AI != nil && (s.AI.TimeoutSeconds < 0 || s.AI.MaxItems < 0) {
		return fmt.Errorf("settings.ai 数值不能为负数: timeout_seconds=%d max_items=%d",
			s.AI.TimeoutSeconds, s.AI.MaxItems)
	}

	seen := make(map[string]bool, len(c.Sources))
	for i, src := range c.Sources {
		name := strings.TrimSpace(src.Name)
		if name == "" {
			return fmt.Errorf("第 %d 个源 name 为空", i+1)
		}
		if seen[name] {
			return fmt.Errorf("源 name 重复: %q", name)
		}
		seen[name] = true

		if !knownSourceTypes[src.Type] {
			return fmt.Errorf("源 %q type 未知: %q（支持 rss / json_api）", name, src.Type)
		}
		if !src.IsEnabled() {
			continue
		}
		if src.Type == "script" {
			// 不报错以兼容现有配置，但必须显式告警：fetcher 会按 RSS 抓取，
			// 结果多半为空，不能让用户以为脚本爬虫已生效。
			slog.Warn("源 type=script 尚不支持，将按 RSS 处理", "source", name)
			continue
		}
		if strings.TrimSpace(src.URL) == "" {
			return fmt.Errorf("源 %q url 为空", name)
		}
		if src.Type == "json_api" && src.JSONConfig == nil {
			return fmt.Errorf("源 %q type=json_api 但缺少 json_config", name)
		}
	}
	return nil
}

// checkUnknownFields 检测配置中的未知字段。
//
// 策略（兼顾兼容与防拼写错误）：
//   - 与已知字段近似的未知字段（如 ai_exmpt 之于 ai_exempt）直接报错——
//     这类拼写错误会让 ai_exempt 等安全相关开关静默失效；
//   - 其余未知字段仅告警日志并保留兼容（历史字段/未来扩展不致加载失败）。
func checkUnknownFields(data []byte) error {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil // 语法错误已由主 Unmarshal 报告，此处不重复
	}
	if err := checkLevel("配置根", root, knownRootFields); err != nil {
		return err
	}

	if raw, ok := root["settings"]; ok {
		var settings map[string]json.RawMessage
		if json.Unmarshal(raw, &settings) == nil {
			if err := checkLevel("settings", settings, knownSettingsFields); err != nil {
				return err
			}
			if rawAI, ok := settings["ai"]; ok {
				var ai map[string]json.RawMessage
				if json.Unmarshal(rawAI, &ai) == nil {
					if err := checkLevel("settings.ai", ai, knownAIFields); err != nil {
						return err
					}
				}
			}
		}
	}

	if raw, ok := root["sources"]; ok {
		var sources []map[string]json.RawMessage
		if json.Unmarshal(raw, &sources) == nil {
			for i, src := range sources {
				label := fmt.Sprintf("第 %d 个源", i+1)
				if rawName, ok := src["name"]; ok {
					var name string
					if json.Unmarshal(rawName, &name) == nil && name != "" {
						label = fmt.Sprintf("源 %q", name)
					}
				}
				if err := checkLevel(label, src, knownSourceFields); err != nil {
					return err
				}
				if rawJC, ok := src["json_config"]; ok {
					var jc map[string]json.RawMessage
					if json.Unmarshal(rawJC, &jc) == nil {
						if err := checkLevel(label+" 的 json_config", jc, knownJSONConfigFields); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

// checkLevel 检查一层对象的未知字段：近似拼写报错，其余告警。
func checkLevel(label string, obj map[string]json.RawMessage, known []string) error {
	knownSet := make(map[string]bool, len(known))
	for _, k := range known {
		knownSet[k] = true
	}
	// 排序保证报错/告警顺序稳定
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		if knownSet[k] {
			continue
		}
		if near := nearestKnownField(k, known); near != "" {
			return fmt.Errorf("%s 含未知字段 %q，疑似 %q 的拼写错误（拼错会导致该设置静默失效）", label, k, near)
		}
		slog.Warn("配置含未知字段，将被忽略", "where", label, "field", k)
	}
	return nil
}

// nearestKnownField 返回与 field 近似的已知字段名，无近似时返回 ""。
// 近似判定：去掉 _/- 后相同，或编辑距离 ≤2（短字段要求 ≤1 避免误报）。
func nearestKnownField(field string, known []string) string {
	norm := func(s string) string {
		return strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(s))
	}
	best, bestDist := "", 1<<30
	for _, k := range known {
		if norm(field) == norm(k) {
			return k
		}
		if d := levenshtein(strings.ToLower(field), k); d < bestDist {
			best, bestDist = k, d
		}
	}
	limit := 2
	if len(field) <= 4 {
		limit = 1
	}
	if bestDist <= limit {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}
