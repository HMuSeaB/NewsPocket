// Package mailer 负责 SMTP SSL 邮件发送。
package mailer

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// Config 邮件配置，从环境变量读取
type Config struct {
	Host       string
	Port       string
	User       string
	Password   string
	Recipients []string
}

// LoadFromEnv 从环境变量读取邮件配置
func LoadFromEnv() (*Config, error) {
	user := os.Getenv("EMAIL_USER")
	pass := os.Getenv("EMAIL_PASS")
	host := os.Getenv("EMAIL_HOST")
	port := os.Getenv("EMAIL_PORT")

	if user == "" || pass == "" {
		return nil, fmt.Errorf("缺失环境变量 EMAIL_USER 或 EMAIL_PASS")
	}

	if host == "" {
		host = "smtp.qq.com"
	}
	if port == "" {
		port = "465"
	}

	// 解析收件人
	recipientEnv := os.Getenv("EMAIL_TO")
	var recipients []string
	if recipientEnv != "" {
		for _, r := range strings.Split(recipientEnv, ",") {
			r = strings.TrimSpace(r)
			if r != "" {
				recipients = append(recipients, r)
			}
		}
	}
	if len(recipients) == 0 {
		recipients = []string{user}
	}

	return &Config{
		Host:       host,
		Port:       port,
		User:       user,
		Password:   pass,
		Recipients: recipients,
	}, nil
}

// smtpSessionTimeout 建连后整个 SMTP 会话的读写 deadline，
// 防止服务端建连后不再响应导致无限挂起（测试可调小）。
var smtpSessionTimeout = 60 * time.Second

// isLocalHost 判断 SMTP 主机是否为本机（localhost / 回环 IP）。
func isLocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// upgradeStartTLS 显式 STARTTLS 升级：非本机服务器不支持 STARTTLS 时
// 明确报错，绝不 fail-open 明文继续（认证凭据与邮件内容都会裸奔）。
// 本机服务器（如本地调试 Mailpit）允许明文。
func upgradeStartTLS(client *smtp.Client, host string, tlsConfig *tls.Config) error {
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("STARTTLS 握手失败: %w", err)
		}
		return nil
	}
	if isLocalHost(host) {
		return nil
	}
	return fmt.Errorf("SMTP 服务器 %s 不支持 STARTTLS，拒绝明文发送", host)
}

// SendHTML 发送 HTML 邮件
func SendHTML(cfg *Config, subject, htmlContent string) error {
	slog.Info("连接 SMTP 服务器", "host", cfg.Host, "port", cfg.Port)

	addr := net.JoinHostPort(cfg.Host, cfg.Port)

	// 构建邮件内容 (MIME)。
	// Date 与 Message-ID 为 RFC 5322 必备头，缺失时部分服务商
	// (QQ/Gmail 等) 会将邮件判定为垃圾邮件甚至直接拒收。
	header := fmt.Sprintf("From: NewsPocket <%s>\r\n", cfg.User)
	header += fmt.Sprintf("To: %s\r\n", strings.Join(cfg.Recipients, ","))
	header += fmt.Sprintf("Subject: %s\r\n", encodeHeaderValue(subject))
	header += fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	header += fmt.Sprintf("Message-ID: <%d@%s>\r\n", time.Now().UnixNano(), domainOf(cfg.User))
	header += "MIME-Version: 1.0\r\n"
	header += "Content-Type: text/html; charset=UTF-8\r\n"
	header += "\r\n"

	message := []byte(header + htmlContent)

	tlsConfig := &tls.Config{
		ServerName: cfg.Host,
	}

	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
	}

	var client *smtp.Client
	var err error

	if cfg.Port == "465" {
		// 隐式 SSL/TLS (通常为 465)
		conn, dialErr := tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
		if dialErr != nil {
			return fmt.Errorf("TLS 连接失败: %w", dialErr)
		}
		// 建连后设会话读写 deadline，覆盖 greeting/认证/投递全程
		_ = conn.SetDeadline(time.Now().Add(smtpSessionTimeout))
		client, err = smtp.NewClient(conn, cfg.Host)
		if err != nil {
			_ = conn.Close()
		}
	} else {
		// 显式 STARTTLS (通常为 587, 25 等)
		conn, dialErr := dialer.Dial("tcp", addr)
		if dialErr != nil {
			return fmt.Errorf("TCP 连接失败: %w", dialErr)
		}
		_ = conn.SetDeadline(time.Now().Add(smtpSessionTimeout))
		client, err = smtp.NewClient(conn, cfg.Host)
		if err != nil {
			_ = conn.Close()
		}
		if err == nil {
			if err = upgradeStartTLS(client, cfg.Host, tlsConfig); err != nil {
				_ = client.Close()
				return err
			}
		}
	}

	if err != nil {
		return fmt.Errorf("SMTP 客户端创建失败: %w", err)
	}
	defer func() {
		// Quit 未被调用时兜底关闭连接；已 Quit 后重复调用仅返回错误，无副作用
		_ = client.Close()
	}()

	// 认证
	auth := smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Host)
	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("SMTP 认证失败: %w", err)
	}

	// 发送
	if err := client.Mail(cfg.User); err != nil {
		return fmt.Errorf("MAIL FROM 失败: %w", err)
	}

	for _, rcpt := range cfg.Recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("RCPT TO (%s) 失败: %w", rcpt, err)
		}
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA 命令失败: %w", err)
	}

	if _, err := w.Write(message); err != nil {
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("关闭数据流失败: %w", err)
	}

	// 显式发送 QUIT 结束会话，让服务端正常落盘投递
	if err := client.Quit(); err != nil {
		slog.Warn("SMTP QUIT 异常（邮件通常已发出）", "error", err)
	}

	slog.Info("邮件发送成功", "recipients", cfg.Recipients)
	return nil
}

// domainOf 从邮箱地址中提取域名部分，用于构造 Message-ID；解析失败时回退到 localhost
func domainOf(addr string) string {
	if idx := strings.LastIndex(addr, "@"); idx >= 0 && idx < len(addr)-1 {
		return addr[idx+1:]
	}
	return "localhost"
}

func encodeHeaderValue(value string) string {
	clean := strings.NewReplacer("\r", "", "\n", "").Replace(value)
	if clean == "" {
		return ""
	}
	for _, r := range clean {
		if r > 127 {
			return mime.QEncoding.Encode("utf-8", clean)
		}
	}
	return clean
}
