package pusher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPusherAllChannels(t *testing.T) {
	var receivedBody []byte
	var receivedContentType string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("Content-Type")
		receivedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer server.Close()

	payload := Payload{
		Title:      "测试早报",
		Markdown:   "# 晨报内容\n- 示例新闻",
		TotalCount: 1,
		AIDigest:   "AI 速览测试",
	}

	t.Run("企业微信推送", func(t *testing.T) {
		p := New([]Config{{Type: ChannelWeCom, URL: server.URL}})
		results := p.PushAll(context.Background(), payload)
		if err := results[ChannelWeCom]; err != nil {
			t.Fatalf("企业微信推送失败: %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(receivedBody, &parsed); err != nil {
			t.Fatalf("解析接收到的请求体失败: %v", err)
		}
		if parsed["msgtype"] != "markdown" {
			t.Errorf("msgtype 应为 markdown，实际为: %v", parsed["msgtype"])
		}
	})

	t.Run("飞书推送", func(t *testing.T) {
		p := New([]Config{{Type: ChannelFeishu, URL: server.URL}})
		results := p.PushAll(context.Background(), payload)
		if err := results[ChannelFeishu]; err != nil {
			t.Fatalf("飞书推送失败: %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(receivedBody, &parsed); err != nil {
			t.Fatalf("解析接收到的请求体失败: %v", err)
		}
		if parsed["msg_type"] != "post" {
			t.Errorf("msg_type 应为 post，实际为: %v", parsed["msg_type"])
		}
	})

	t.Run("钉钉推送", func(t *testing.T) {
		p := New([]Config{{Type: ChannelDingTalk, URL: server.URL}})
		results := p.PushAll(context.Background(), payload)
		if err := results[ChannelDingTalk]; err != nil {
			t.Fatalf("钉钉推送失败: %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(receivedBody, &parsed); err != nil {
			t.Fatalf("解析接收到的请求体失败: %v", err)
		}
		if parsed["msgtype"] != "markdown" {
			t.Errorf("msgtype 应为 markdown，实际为: %v", parsed["msgtype"])
		}
	})

	t.Run("通用 Webhook 推送", func(t *testing.T) {
		p := New([]Config{{Type: ChannelWebhook, URL: server.URL}})
		results := p.PushAll(context.Background(), payload)
		if err := results[ChannelWebhook]; err != nil {
			t.Fatalf("Webhook 推送失败: %v", err)
		}

		if !strings.Contains(receivedContentType, "application/json") {
			t.Errorf("Content-Type 应为 application/json")
		}
	})
}

// 2xx + 业务错误码必须判失败，不能当成功（企微/钉钉 errcode、飞书 code、Telegram ok=false）。
func TestPusherBusinessErrorOn200(t *testing.T) {
	cases := []struct {
		name    string
		channel ChannelType
		body    string
	}{
		{"企业微信 errcode 非零", ChannelWeCom, `{"errcode":93000,"errmsg":"invalid webhook url"}`},
		{"钉钉 errcode 非零", ChannelDingTalk, `{"errcode":310000,"errmsg":"sign not match"}`},
		{"飞书 code 非零", ChannelFeishu, `{"code":19021,"msg":"sign match fail"}`},
		{"飞书 StatusCode 非零", ChannelFeishu, `{"StatusCode":19001,"StatusMessage":"param invalid"}`},
		{"Telegram ok=false", ChannelTelegram, `{"ok":false,"description":"chat not found"}`},
		{"已知渠道响应体无法解析", ChannelWeCom, `<html>gateway error</html>`},
		{"企业微信缺 errcode", ChannelWeCom, `{}`},
		{"钉钉缺 errcode", ChannelDingTalk, `{"errmsg":"ok"}`},
		{"飞书缺状态字段", ChannelFeishu, `{}`},
		{"Telegram 缺 ok", ChannelTelegram, `{"result":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()

			p := New(nil)
			err := p.postJSON(context.Background(), tc.channel, server.URL, map[string]string{"x": "y"})
			if err == nil {
				t.Fatalf("业务错误应返回 error，实际为 nil")
			}
		})
	}

	// 明确成功标志必须判成功。
	successCases := []struct {
		name    string
		channel ChannelType
		body    string
	}{
		{"企业微信 errcode=0", ChannelWeCom, `{"errcode":0,"errmsg":"ok"}`},
		{"钉钉 errcode=0", ChannelDingTalk, `{"errcode":0,"errmsg":"ok"}`},
		{"飞书 code=0", ChannelFeishu, `{"code":0,"msg":"success"}`},
		{"飞书 StatusCode=0", ChannelFeishu, `{"StatusCode":0,"StatusMessage":"success"}`},
		{"Telegram ok=true", ChannelTelegram, `{"ok":true,"result":{}}`},
	}
	for _, tc := range successCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			p := New(nil)
			if err := p.postJSON(context.Background(), tc.channel, server.URL, map[string]string{"x": "y"}); err != nil {
				t.Fatalf("明确成功标志应成功: %v", err)
			}
		})
	}

	// 通用 Webhook 无业务语义：2xx 任意响应体都算成功；已知渠道空体（204）算成功。
	t.Run("通用 Webhook 与空响应体", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()
		p := New(nil)
		if err := p.postJSON(context.Background(), ChannelWebhook, server.URL, Payload{}); err != nil {
			t.Errorf("通用 Webhook 204 应成功: %v", err)
		}
		if err := p.postJSON(context.Background(), ChannelWeCom, server.URL, Payload{}); err != nil {
			t.Errorf("企业微信空响应体应成功: %v", err)
		}
	})
}

// 推送失败的错误字符串绝不能含 webhook 密钥 / Telegram bot token
// （PushAll 会把错误原样打进 slog）。
func TestPusherErrorRedactsSecrets(t *testing.T) {
	const secret = "SECRETKEY123456"

	// 网络失败：连接已关闭的端口，*url.Error 内嵌完整 URL。
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	p := New([]Config{{Type: ChannelWeCom, URL: deadURL + "/cgi-bin/webhook/send?key=" + secret}})
	err := p.PushAll(context.Background(), Payload{Title: "t", Markdown: "m"})[ChannelWeCom]
	if err == nil {
		t.Fatal("连接失败应返回 error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("错误信息泄露 webhook key: %v", err)
	}

	// Telegram token 在 URL 路径里。
	err = p.postJSON(context.Background(), ChannelTelegram,
		deadURL+"/bot"+secret+"/sendMessage", map[string]string{"x": "y"})
	if err == nil {
		t.Fatal("连接失败应返回 error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("错误信息泄露 Telegram bot token: %v", err)
	}

	// 非 2xx 且响应体回显密钥时同样脱敏。
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("bad key=" + secret + " access_token=" + secret))
	}))
	defer echo.Close()
	err = p.postJSON(context.Background(), ChannelDingTalk,
		echo.URL+"/robot/send?access_token="+secret, map[string]string{"x": "y"})
	if err == nil {
		t.Fatal("400 应返回 error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("错误信息泄露 access_token: %v", err)
	}
}
