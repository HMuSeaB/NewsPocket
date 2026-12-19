package renderer

import (
	"fmt"
	"net/url"
	"strings"
)

// escapeMarkdownText 转义外部文本（标题/摘要/来源名等）中的 Markdown
// 链接语法字符，防止标题里的 ](evil) 之类注入链接；同时压平换行，
// 避免破坏列表/标题结构。正常文本不受影响。
func escapeMarkdownText(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	r := strings.NewReplacer(
		`\`, `\\`,
		"[", `\[`,
		"]", `\]`,
	)
	return r.Replace(s)
}

// escapeMarkdownTableCell 表格单元格转义：额外处理 | 以免撑破表格列。
func escapeMarkdownTableCell(s string) string {
	return strings.ReplaceAll(escapeMarkdownText(s), "|", `\|`)
}

// markdownLinkDestination 生成可点击的链接目标：
// 仅允许 http/https（javascript: 等一律不生成链接，返回空）；
// 正常 URL 原样保留，含空格/括号/尖括号等会破坏 () 语法的字符时百分号编码。
func markdownLinkDestination(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "http" && scheme != "https" {
		return ""
	}
	r := strings.NewReplacer(
		" ", "%20",
		"(", "%28",
		")", "%29",
		"<", "%3C",
		">", "%3E",
		`"`, "%22",
		`\`, "%5C",
		"\n", "",
		"\r", "",
	)
	return r.Replace(raw)
}

// RenderMarkdown 将晨报数据渲染为排版优雅的 GitHub Flavored Markdown 文本。
// 适用于：导出 output.md、Webhook (飞书/企业微信/钉钉/Telegram) 推送、以及同步到个人知识库。
func (r *Renderer) RenderMarkdown(data TemplateData, rawAIDigest string) string {
	var sb strings.Builder

	// 1. 标题与头部元数据
	sb.WriteString(fmt.Sprintf("# 📰 %s\n\n", escapeMarkdownText(data.Title)))
	sb.WriteString(fmt.Sprintf("> 📅 **日期**: %s &nbsp;|&nbsp; 📊 **新闻总数**: %d 条 &nbsp;|&nbsp; 📡 **有效信源**: %d 个 &nbsp;|&nbsp; 📑 **板块**: %d 个\n\n",
		data.Date, data.TotalCount, data.SourceCount, data.CategoryCount))
	sb.WriteString("---\n\n")

	// 2. 今日 AI 核心要闻 1 分钟速读（若有）
	cleanAIDigest := strings.TrimSpace(rawAIDigest)
	if cleanAIDigest != "" {
		sb.WriteString("### ⚡ 今日 AI 核心要闻速览 (1 分钟速读)\n\n")
		sb.WriteString(cleanAIDigest)
		sb.WriteString("\n\n---\n\n")
	}

	// 3. 各板块新闻内容
	for _, section := range data.Sections {
		sb.WriteString(fmt.Sprintf("## 📌 %s\n\n", escapeMarkdownText(section.Name)))

		for _, group := range section.Groups {
			sb.WriteString(fmt.Sprintf("### 📡 %s (%d)\n\n", escapeMarkdownText(group.Name), len(group.Items)))

			for _, item := range group.Items {
				// 标题带链接（标题转义防注入，链接目标校验 scheme 并编码特殊字符）
				linkTitle := escapeMarkdownText(item.Title)
				if dest := markdownLinkDestination(item.Link); dest != "" {
					linkTitle = fmt.Sprintf("[%s](%s)", linkTitle, dest)
				}

				// 附加信息：时间、评分（去掉反引号/换行以免破坏 `...` 包裹）
				metaInfo := strings.NewReplacer("`", "", "\r", " ", "\n", " ").Replace(item.Time)
				if item.Score > 0 {
					metaInfo = fmt.Sprintf("%s · ⭐ 认知评分: %.1f", metaInfo, item.Score)
				}

				sb.WriteString(fmt.Sprintf("- **%s** `[%s]`\n", linkTitle, metaInfo))
				if item.Summary != "" && item.Summary != item.Title {
					sb.WriteString(fmt.Sprintf("  > %s\n", escapeMarkdownText(item.Summary)))
				}
			}
			sb.WriteString("\n")
		}
	}

	// 4. 统计信息
	if len(data.SourceStats) > 0 {
		sb.WriteString("### 📊 信源分布统计\n\n")
		sb.WriteString("| 来源平台 | 收录条数 | 占比 |\n")
		sb.WriteString("| :--- | :--- | :--- |\n")
		for _, stat := range data.SourceStats {
			sb.WriteString(fmt.Sprintf("| %s | %d | %d%% |\n", escapeMarkdownTableCell(stat.Name), stat.Count, stat.Percentage))
		}
		sb.WriteString("\n")
	}

	// 5. 页脚
	sb.WriteString("---\n")
	sb.WriteString("*本简报由 [NewsPocket](https://github.com/HMuSeaB/NewsPocket) 自动化引擎生成 · 轻量、极速、无广告*\n")

	return sb.String()
}
