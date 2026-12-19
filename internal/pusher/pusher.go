// Package pusher 提供多渠道消息推送功能，
// 支持 企业微信群机器人、飞书自定义机器人、钉钉机器人、Telegram Bot 及通用 Webhook。
package pusher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ChannelType 推送渠道类型
type ChannelType string

const (
	ChannelFeishu   ChannelType = "feishu"
	ChannelWeCom    ChannelType = "wecom"
	ChannelDingTalk ChannelType = "dingtalk"
	ChannelTelegram ChannelType = "telegram"
	ChannelWebhook  ChannelType = "webhook"
)

// Config 单个推送渠道配置
type Config struct {
	Type     ChannelType `json:"type"`
	URL      string      `json:"url"`
	Token    string      `json:"token,omitempty"`   // 针对 Telegram
	ChatID   string      `json:"chat_id,omitempty"` // 针对 Telegram
	Disabled bool        `json:"disabled,omitempty"`
}

// Payload 推送的消息体数据
type Payload struct {
	Title      string `json:"title"`
	Markdown   string `json:"markdown"`
	TotalCount int    `json:"total_count"`
	AIDigest   string `json:"ai_digest,omitempty"`
}

// Pusher 多通道推送客户端
type Pusher struct {
	client  *http.Client
	configs []Config
}

// New 创建推送管理器
func New(configs []Config) *Pusher {
	return &Pusher{
		client: &http.Client{
			Timeout: 15 * time.Second,
		},
		configs: configs,
	}
}

// LoadFromEnv 从环境变量自动发现启用的推送渠道
func LoadFromEnv() []Config {
	var configs []Config

	if url := os.Getenv("WECOM_WEBHOOK"); url != "" {
		configs = append(configs, Config{Type: ChannelWeCom, URL: url})
	}
	if url := os.Getenv("FEISHU_WEBHOOK"); url != "" {
		configs = append(configs, Config{Type: ChannelFeishu, URL: url})
	}
	if url := os.Getenv("DINGTALK_WEBHOOK"); url != "" {
		configs = append(configs, Config{Type: ChannelDingTalk, URL: url})
	}
	if token := os.Getenv("TELEGRAM_BOT_TOKEN"); token != "" {
		chatID := os.Getenv("TELEGRAM_CHAT_ID")
		if chatID != "" {
			configs = append(configs, Config{
				Type:   ChannelTelegram,
				Token:  token,
				ChatID: chatID,
			})
		}
	}
	if url := os.Getenv("WEBHOOK_URL"); url != "" {
		configs = append(configs, Config{Type: ChannelWebhook, URL: url})
	}

	return configs
}

// HasActiveChannels 判断是否有可用的推送通道
func (p *Pusher) HasActiveChannels() bool {
	for _, c := range p.configs {
		if !c.Disabled {
			return true
		}
	}
	return false
}

// PushAll 向所有配置的通道并发推送消息
func (p *Pusher) PushAll(ctx context.Context, payload Payload) map[ChannelType]error {
	results := make(map[ChannelType]error)

	for _, cfg := range p.configs {
		if cfg.Disabled {
			continue
		}

		var err error
		switch cfg.Type {
		case ChannelWeCom:
			err = p.sendWeCom(ctx, cfg.URL, payload)
		case ChannelFeishu:
			err = p.sendFeishu(ctx, cfg.URL, payload)
		case ChannelDingTalk:
			err = p.sendDingTalk(ctx, cfg.URL, payload)
		case ChannelTelegram:
			err = p.sendTelegram(ctx, cfg.Token, cfg.ChatID, payload)
		case ChannelWebhook:
			err = p.sendGenericWebhook(ctx, cfg.URL, payload)
		default:
			err = fmt.Errorf("不支持的推送通道类型: %s", cfg.Type)
		}

		results[cfg.Type] = err
		if err != nil {
			slog.Error("渠道推送失败", "channel", cfg.Type, "error", err)
		} else {
			slog.Info("渠道推送成功", "channel", cfg.Type)
		}
	}

	return results
}

// truncateUTF8Bytes 按字节上限截断且不切坏 UTF-8 多字节字符。
func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := s[:maxBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// truncateRunes 按字符数上限截断。
func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// sendWeCom 推送至企业微信机器人
func (p *Pusher) sendWeCom(ctx context.Context, webhookURL string, payload Payload) error {
	// 企业微信 Markdown 限制单条 4096 字节
	content := payload.Markdown
	if len(content) > 3800 {
		content = truncateUTF8Bytes(content, 3800) + "\n\n...(内容过长已截断，完整请查看邮件)"
	}

	body := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": content,
		},
	}
	return p.postJSON(ctx, ChannelWeCom, webhookURL, body)
}

// sendFeishu 推送至飞书机器人
func (p *Pusher) sendFeishu(ctx context.Context, webhookURL string, payload Payload) error {
	// 飞书富文本 post 格式
	lines := strings.Split(payload.Markdown, "\n")
	var elements []map[string]interface{}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		elements = append(elements, map[string]interface{}{
			"tag":  "text",
			"text": l + "\n",
		})
	}

	body := map[string]interface{}{
		"msg_type": "post",
		"content": map[string]interface{}{
			"post": map[string]interface{}{
				"zh_cn": map[string]interface{}{
					"title":   payload.Title,
					"content": [][]map[string]interface{}{elements},
				},
			},
		},
	}
	return p.postJSON(ctx, ChannelFeishu, webhookURL, body)
}

// sendDingTalk 推送至钉钉机器人
func (p *Pusher) sendDingTalk(ctx context.Context, webhookURL string, payload Payload) error {
	body := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": payload.Title,
			"text":  payload.Markdown,
		},
	}
	return p.postJSON(ctx, ChannelDingTalk, webhookURL, body)
}

// sendTelegram 推送至 Telegram Bot
func (p *Pusher) sendTelegram(ctx context.Context, token, chatID string, payload Payload) error {
	apiURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)

	text := payload.Markdown
	// Telegram 限制 4096 字符（按字符计，非字节）
	if utf8.RuneCountInString(text) > 4000 {
		text = truncateRunes(text, 4000) + "\n\n...(truncated)"
	}

	body := map[string]interface{}{
		"chat_id": chatID,
		"text":    text,
	}
	return p.postJSON(ctx, ChannelTelegram, apiURL, body)
}

// sendGenericWebhook 通用 Webhook 推送
func (p *Pusher) sendGenericWebhook(ctx context.Context, webhookURL string, payload Payload) error {
	return p.postJSON(ctx, ChannelWebhook, webhookURL, payload)
}

// sensitiveQueryKeys URL 查询参数中视为密钥的键名（小写比较）。
// 企业微信 key、飞书/钉钉 access_token、钉钉加签 sign 等均在此列。
var sensitiveQueryKeys = map[string]bool{
	"key": true, "access_token": true, "token": true, "sign": true,
	"secret": true, "api_key": true, "apikey": true, "auth": true,
	"password": true,
}

// botTokenPattern 匹配 Telegram URL 路径中的 /bot<token>/ 段。
var botTokenPattern = regexp.MustCompile(`/bot[^/\s"']+/`)

// sensitiveParamPattern 匹配错误文本中残留的密钥查询参数。
var sensitiveParamPattern = regexp.MustCompile(`(?i)([?&](?:key|access_token|token|sign|secret|api_key|apikey|auth|password)=)[^&\s"']+`)

// redactSecrets 从文本中抹除 rawURL 里携带的密钥：
// Telegram bot token（路径段）与敏感查询参数值，并兜底正则脱敏同类残留。
// 推送错误会被 PushAll 打进日志，绝不能把完整 webhook URL / token 带出去。
func redactSecrets(text, rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil {
		for k, vs := range u.Query() {
			if !sensitiveQueryKeys[strings.ToLower(k)] {
				continue
			}
			for _, v := range vs {
				if v != "" {
					text = strings.ReplaceAll(text, v, "***")
				}
			}
		}
		if m := botTokenPattern.FindString(u.Path); m != "" {
			token := strings.TrimSuffix(strings.TrimPrefix(m, "/bot"), "/")
			if token != "" {
				text = strings.ReplaceAll(text, token, "***")
			}
		}
	}
	text = botTokenPattern.ReplaceAllString(text, "/bot***/")
	text = sensitiveParamPattern.ReplaceAllString(text, "${1}***")
	return text
}

// sanitizeErr 把底层错误转成可安全记录的错误：
// *url.Error 内嵌完整请求 URL（含密钥），只保留其内层原因并整体脱敏。
func sanitizeErr(err error, rawURL string) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	return errors.New(redactSecrets(err.Error(), rawURL))
}

// channelResponse 各渠道 2xx 响应体中的业务状态字段（指针区分缺失与零值）。
// 企业微信/钉钉: {"errcode":0,"errmsg":"ok"}
// 飞书: {"code":0,"msg":"success"}（旧版 {"StatusCode":0,...}，部分网关回 errcode）
// Telegram: {"ok":true,...}，失败 {"ok":false,"description":"..."}
type channelResponse struct {
	ErrCode     *int   `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
	Code        *int   `json:"code"`
	Msg         string `json:"msg"`
	StatusCode  *int   `json:"StatusCode"`
	StatusMsg   string `json:"StatusMessage"`
	OK          *bool  `json:"ok"`
	Description string `json:"description"`
}

// checkChannelResponse 按渠道语义判定 2xx 响应体是否业务成功。
// 通用 Webhook 无统一语义，2xx 即成功，不解析响应体。
// 已知渠道空响应体（如 204）视为成功；非空但无法解析视为失败，
// 避免把网关错误页误报为推送成功。
func checkChannelResponse(channel ChannelType, body []byte) error {
	if channel == ChannelWebhook || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var resp channelResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("渠道 %s 返回无法解析的响应体: %s", channel, truncate(string(body), 256))
	}
	// 已知渠道必须带明确的成功状态标志：合法 JSON 但缺失状态字段
	// （如网关返回 {}）不能误判为送达，否则条目会被写入 history 去重、
	// 造成静默漏报。空响应体/204 已在上面按成功处理。
	switch channel {
	case ChannelTelegram:
		if resp.OK == nil {
			return fmt.Errorf("Telegram 响应缺少 ok 状态字段，无法确认送达: %s", truncate(string(body), 256))
		}
		if !*resp.OK {
			return fmt.Errorf("Telegram 推送失败: %s", firstNonEmpty(resp.Description, truncate(string(body), 256)))
		}
	case ChannelFeishu:
		if resp.Code == nil && resp.StatusCode == nil && resp.ErrCode == nil {
			return fmt.Errorf("飞书响应缺少状态字段，无法确认送达: %s", truncate(string(body), 256))
		}
		if resp.Code != nil && *resp.Code != 0 {
			return fmt.Errorf("飞书推送失败 (code=%d): %s", *resp.Code, resp.Msg)
		}
		if resp.StatusCode != nil && *resp.StatusCode != 0 {
			return fmt.Errorf("飞书推送失败 (StatusCode=%d): %s", *resp.StatusCode, resp.StatusMsg)
		}
		if resp.ErrCode != nil && *resp.ErrCode != 0 {
			return fmt.Errorf("飞书推送失败 (errcode=%d): %s", *resp.ErrCode, resp.ErrMsg)
		}
	default: // 企业微信 / 钉钉
		if resp.ErrCode == nil {
			return fmt.Errorf("渠道 %s 响应缺少 errcode 状态字段，无法确认送达: %s", channel, truncate(string(body), 256))
		}
		if *resp.ErrCode != 0 {
			return fmt.Errorf("渠道 %s 推送失败 (errcode=%d): %s", channel, *resp.ErrCode, resp.ErrMsg)
		}
	}
	return nil
}

func truncate(s string, max int) string {
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// pushRetryDelay 推送重试退避（测试可置零）。
var pushRetryDelay = func(attempt int) time.Duration {
	return time.Duration(500<<attempt) * time.Millisecond
}

// parsePushRetryAfter 解析 Retry-After：支持秒数与 HTTP-date 两种合法格式，
// 封顶 10s，非法/已过期返回 0。
func parsePushRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if sec, err := strconv.Atoi(value); err == nil {
		if sec <= 0 {
			return 0
		}
		if d := time.Duration(sec) * time.Second; d < 10*time.Second {
			return d
		}
		return 10 * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		if d > 10*time.Second {
			return 10 * time.Second
		}
		return d
	}
	return 0
}

// postJSON 执行标准 HTTP POST 发送 JSON，并按渠道语义判定业务结果。
// 返回的错误一律脱敏，不含 webhook URL 中的密钥或 Telegram bot token。
// 重试策略：仅对 429/5xx（服务端明确未处理/限流）做至多 3 次尝试，
// 429 尊重 Retry-After（秒数或 HTTP-date，封顶 10s）；网络超时/连接中断
// 不重试——无幂等键时服务端可能已收到，重试会重复推送；其余 4xx 与
// 2xx 业务错误不重试。
func (p *Pusher) postJSON(ctx context.Context, channel ChannelType, rawURL string, payload interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("序列化请求体失败: %w", err)
	}

	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("创建 HTTP 请求失败: %w", sanitizeErr(err, rawURL))
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")

		resp, err := p.client.Do(req)
		if err != nil {
			// 网络错误不重试，避免无幂等键时重复投递。
			return fmt.Errorf("网络请求失败: %w", sanitizeErr(err, rawURL))
		}

		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		retryAfter := resp.Header.Get("Retry-After")
		resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if err := checkChannelResponse(channel, respBytes); err != nil {
				return errors.New(redactSecrets(err.Error(), rawURL))
			}
			return nil
		}

		lastErr = fmt.Errorf("接口返回异常状态码 %d: %s",
			resp.StatusCode, redactSecrets(truncate(string(respBytes), 512), rawURL))

		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if !retryable || attempt == maxAttempts-1 {
			return lastErr
		}

		delay := pushRetryDelay(attempt)
		if ra := parsePushRetryAfter(retryAfter); ra > delay {
			delay = ra
		}
		if !waitPushRetry(ctx, delay) {
			return ctx.Err()
		}
	}

	return lastErr
}

func waitPushRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}
