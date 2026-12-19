// Package digest 编排「并发抓取 → 解析清洗 → 跨日去重 → 分类分组 → AI 速览 → 双模渲染(HTML/Markdown)」
// 的完整晨报生成流程，供 CLI (cmd/newspocket) 与 GUI (cmd/newspocket-gui) 共用，
// 避免两端各维护一份重复的主流程。
package digest

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"time"

	"github.com/HMuSeaB/NewsPocket/internal/ai"
	"github.com/HMuSeaB/NewsPocket/internal/config"
	"github.com/HMuSeaB/NewsPocket/internal/fetcher"
	"github.com/HMuSeaB/NewsPocket/internal/history"
	"github.com/HMuSeaB/NewsPocket/internal/parser"
	"github.com/HMuSeaB/NewsPocket/internal/renderer"
	"github.com/HMuSeaB/NewsPocket/internal/timeutil"
)

// 无内容类哨兵错误：调用方（CLI/GUI）按业务提示处理，而非视为故障。
var (
	// ErrNoSources 表示配置中没有任何启用的新闻源
	ErrNoSources = errors.New("没有启用的新闻源")
	// ErrNoResults 表示所有源均抓取失败或返回空内容
	ErrNoResults = errors.New("未抓取到任何内容")
	// ErrNoItems 表示抓取到了原始数据，但经时间过滤与清洗后无有效条目
	ErrNoItems = errors.New("解析后无有效内容")
)

// Options 单次晨报生成的可调参数
type Options struct {
	FetchTimeout time.Duration // 单个源的抓取超时时间
	TitleSuffix  string        // 邮件标题后缀，如 " (测试)"、" (实时预览)"
	// HistoryStore 可选跨日历史去重库。Build 仅用它做只读去重过滤，
	// 不记录、不落盘；外发成功后由调用方用 Result.HistoryItems 记录，
	// 避免测试模式/外发失败时条目被误记为已推送而静默丢报。
	HistoryStore *history.Store
}

// FailedSource 抓取失败的源及其原因，用于向用户反馈
type FailedSource struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

// SourceReport 单个源的抓取健康度概览
type SourceReport struct {
	Name     string        `json:"name"`
	URL      string        `json:"url"`
	Duration time.Duration `json:"duration"`
	Items    int           `json:"items"`
	Error    string        `json:"error,omitempty"`
}

// Result 一次晨报生成的产物
type Result struct {
	HTML          string            // 渲染完成的完整邮件 HTML
	Markdown      string            // 渲染完成的完整 Markdown 晨报
	Title         string            // 邮件标题
	TotalCount    int               // 有效新闻总条数
	SourceCount   int               // 贡献内容的来源数
	CategoryCount int               // 分类板块数
	AIDigest      string            // AI 生成的原始 Markdown 速览（未启用或失败时为空）
	HistoryItems  []parser.NewsItem // 本次收录条目，待外发成功后由调用方记录到 history
	FailedSources []FailedSource    // 本次抓取失败的源清单
	SourceReports []SourceReport    // 每个源的健康度和抓取执行报告
}

// Build 执行完整的晨报生成流程。
//
// aiClient 传 nil 或未配置 APIKey 时跳过 AI 速览；AI 调用失败仅记录警告并
// 降级为普通晨报，不会导致整体失败。
func Build(ctx context.Context, cfg *config.Config, aiClient *ai.Client, opts Options) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sources := cfg.EnabledSources()
	if len(sources) == 0 {
		return nil, ErrNoSources
	}
	slog.Info("配置加载完成", "total", len(cfg.Sources), "enabled", len(sources))

	// 1. 并发抓取
	if opts.FetchTimeout <= 0 {
		opts.FetchTimeout = 20 * time.Second
	}
	results := fetcher.New(opts.FetchTimeout).FetchAll(ctx, sources)

	var failedSources []FailedSource
	var sourceReports []SourceReport

	for _, r := range results {
		report := SourceReport{
			Name:     r.Source.Name,
			URL:      r.Source.URL,
			Duration: r.Duration,
			Items:    len(r.Entries),
		}

		if r.Err != nil {
			report.Error = r.Err.Error()
			failedSources = append(failedSources, FailedSource{
				Name:   r.Source.Name,
				URL:    r.Source.URL,
				Reason: r.Err.Error(),
			})
		}
		sourceReports = append(sourceReports, report)
	}

	if len(results) == len(failedSources) && len(failedSources) > 0 {
		return nil, fmt.Errorf("%w: 全部 %d 个源均失败", ErrNoResults, len(failedSources))
	}

	// 2. 解析和清洗
	p := parser.New(cfg.Settings.SummaryMaxLength, cfg.Settings.HoursLookback)
	allItems := p.ParseAll(results, cfg.Settings.MaxItemsPerSource)
	if len(allItems) == 0 {
		return nil, ErrNoItems
	}

	// 2.3 跨日持久化去重 (若配置了 HistoryStore)
	// 全是旧闻时保底保留条目避免空晨报，但保底条目不再刷新历史时间戳，
	// 否则保留期永不届满、条目永远解不了禁（见下方记录步骤）。
	historyFallback := false
	if opts.HistoryStore != nil {
		freshItems, skipped := opts.HistoryStore.FilterUnseen(allItems)
		slog.Info("跨日历史去重完成", "original", len(allItems), "skipped", skipped, "fresh", len(freshItems))
		if len(freshItems) > 0 {
			allItems = freshItems
		} else {
			historyFallback = true
			slog.Warn("经跨日去重后无全新条目，保留精选条目避免空晨报（不刷新历史时间戳）")
		}
	}

	// 2.5 Jev 认知增强：智能打分、降噪与重排序 (若配置了 TYPESAFE_API_KEY)
	jevClient := ai.NewJevClient("", "")
	if jevClient.IsEnabled() {
		reranker := ai.NewJevReranker(jevClient)
		slog.Info("启用 Jev 认知重排序与降噪引擎", "raw_items", len(allItems))
		if rankedItems, err := reranker.RerankAndFilter(ctx, allItems, 30, ""); err == nil && len(rankedItems) > 0 {
			allItems = rankedItems
		}
	}

	// 3. 分组统计
	sections := parser.GroupByCategory(allItems, cfg.Sources)

	sourceSet := make(map[string]struct{})
	for _, item := range allItems {
		// 分类+源名复合键，避免同名源被合并少计
		sourceSet[item.Category+"\x00"+item.Source] = struct{}{}
	}

	slog.Info("统计信息",
		"total", len(allItems),
		"sources", len(sourceSet),
		"categories", len(sections),
		"failed_sources", len(failedSources),
	)

	// 4. 可选 AI 要闻速览提炼（失败降级为普通晨报）
	var aiDigest string
	var aiSummaryHTML template.HTML
	if aiClient != nil && aiClient.IsEnabled() {
		digest, aiErr := aiClient.GenerateDailyDigest(ctx, allItems)
		if aiErr != nil {
			slog.Warn("AI 速览生成失败，降级为普通晨报", "error", aiErr)
		} else if digest != "" {
			aiDigest = digest
			aiSummaryHTML = renderer.FormatAISummaryToHTML(digest)
		}
	}

	// 5. 渲染
	today := timeutil.TodayString()
	title := fmt.Sprintf("NewsPocket 晨报 - %s%s", today, opts.TitleSuffix)

	tmplData := renderer.TemplateData{
		Title:         title,
		Date:          today,
		TotalCount:    len(allItems),
		SourceCount:   len(sourceSet),
		CategoryCount: len(sections),
		Sections:      sections,
		AISummary:     aiSummaryHTML,
	}

	rnd := renderer.New()
	htmlContent, err := rnd.Render(tmplData)
	if err != nil {
		return nil, fmt.Errorf("模板渲染失败: %w", err)
	}

	// 生成 Markdown 格式
	markdownContent := rnd.RenderMarkdown(tmplData, aiDigest)

	// 注意：此处不记录 history。条目经 Result.HistoryItems 交回调用方，
	// 至少一个外发渠道成功后再落盘（见 cmd/newspocket）。
	// 全旧闻保底时 HistoryItems 为空，避免刷新时间戳导致条目永不解禁。
	var historyItems []parser.NewsItem
	if !historyFallback {
		historyItems = allItems
	}

	return &Result{
		HTML:          htmlContent,
		Markdown:      markdownContent,
		Title:         title,
		TotalCount:    len(allItems),
		SourceCount:   len(sourceSet),
		CategoryCount: len(sections),
		AIDigest:      aiDigest,
		HistoryItems:  historyItems,
		FailedSources: failedSources,
		SourceReports: sourceReports,
	}, nil
}
