package parser

import (
	"net/url"
	"strings"
	"unicode"
)

// trackingParams 常见跟踪、推广与埋点参数清单（小写匹配）
var trackingParams = map[string]bool{
	// Google Analytics / Universal Tracking
	"utm_source":   true,
	"utm_medium":   true,
	"utm_campaign": true,
	"utm_term":     true,
	"utm_content":  true,
	"utm_id":       true,
	"utm_reader":   true,

	// 社交网络与各大平台追踪
	"spm_id_from": true, // Bilibili
	"from_source": true,
	"from":        true,
	"ref":         true,
	"source":      true,
	"feature":     true,
	"refer_flag":  true, // Weibo
	"ouid":        true,
	"fbclid":      true, // Facebook
	"gclid":       true, // Google Ads
	"_hsenc":      true, // HubSpot
	"_hsmi":       true,
	"mc_cid":      true, // MailChimp
	"mc_eid":      true,
	"zanpid":      true,
}

// CleanURL 清洗展示链接中的跟踪参数，保留核心有效查询参数。
// 去重用的深度规范化（fragment/尾斜杠/host 大小写等）见 CanonicalURLKey。
func CleanURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		// 若无法标准解析，退回到简单字符串修剪
		return rawURL
	}

	if parsed.RawQuery == "" {
		return parsed.String()
	}

	query := parsed.Query()
	hasChanges := false

	for key := range query {
		lowerKey := strings.ToLower(key)
		if trackingParams[lowerKey] || strings.HasPrefix(lowerKey, "utm_") {
			query.Del(key)
			hasChanges = true
		}
	}

	if hasChanges {
		parsed.RawQuery = query.Encode()
	}

	return parsed.String()
}

// CanonicalURLKey 生成去重用的规范化链接键：
// scheme 统一为 https（http/https 视为同一条）、host 小写并去 www. 前缀与默认端口、
// 去 fragment、去路径尾斜杠、去跟踪参数、query 按键排序。
// 仅用于去重键，不改写展示链接（CleanURL 仍只清跟踪参数，避免破坏锚点/哈希路由链接）。
// 无法解析或无 host 时退回小写去空白的原文。
func CanonicalURLKey(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return strings.ToLower(rawURL)
	}

	host := strings.ToLower(parsed.Hostname())
	host = strings.TrimPrefix(host, "www.")
	if port := parsed.Port(); port != "" && port != "80" && port != "443" {
		host = host + ":" + port
	}

	path := parsed.Path
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	if path == "" {
		path = "/"
	}

	query := parsed.Query()
	for key := range query {
		lowerKey := strings.ToLower(key)
		if trackingParams[lowerKey] || strings.HasPrefix(lowerKey, "utm_") {
			query.Del(key)
		}
	}

	key := "https://" + host + path
	if encoded := query.Encode(); encoded != "" { // Encode 按键排序
		key += "?" + encoded
	}
	return key
}

// NormalizedTitleKey 生成去重用的标题第二键：小写、仅保留字母与数字
// （去掉空白与标点差异）。归一化后不足 4 个字符时返回空，
// 避免「快讯」之类过短通用标题误杀不同条目。
func NormalizedTitleKey(title string) string {
	var sb strings.Builder
	count := 0
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
			count++
		}
	}
	if count < 4 {
		return ""
	}
	return sb.String()
}
