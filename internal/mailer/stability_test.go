package mailer

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"testing"
	"time"
)

// fakeSMTP 启动一个只应答 greeting 与 EHLO（不宣告 STARTTLS）的假服务器。
func fakeSMTP(t *testing.T) (addr string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = fmt.Fprintf(conn, "220 fake ESMTP\r\n")
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(strings.ToUpper(line), "EHLO") || strings.HasPrefix(strings.ToUpper(line), "HELO") {
				_, _ = fmt.Fprintf(conn, "250-fake\r\n250 AUTH PLAIN\r\n")
			} else {
				_, _ = fmt.Fprintf(conn, "250 OK\r\n")
			}
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestUpgradeStartTLSFailsClosedForRemoteHost(t *testing.T) {
	addr, closeFn := fakeSMTP(t)
	defer closeFn()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	client, err := smtp.NewClient(conn, "smtp.example.com")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	err = upgradeStartTLS(client, "smtp.example.com", &tls.Config{ServerName: "smtp.example.com"})
	if err == nil || !strings.Contains(err.Error(), "不支持 STARTTLS") {
		t.Fatalf("expected fail-closed STARTTLS error, got %v", err)
	}
}

func TestUpgradeStartTLSAllowsLocalPlaintext(t *testing.T) {
	addr, closeFn := fakeSMTP(t)
	defer closeFn()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	client, err := smtp.NewClient(conn, "127.0.0.1")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	if err := upgradeStartTLS(client, "127.0.0.1", &tls.Config{ServerName: "127.0.0.1"}); err != nil {
		t.Fatalf("local plaintext should be allowed, got %v", err)
	}
}

// 建连后服务端不发 greeting：会话 deadline 应让 SendHTML 快速失败而非无限挂起。
func TestSendHTMLSessionDeadline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(5 * time.Second) // 永远不发 greeting
	}()

	original := smtpSessionTimeout
	smtpSessionTimeout = 200 * time.Millisecond
	defer func() { smtpSessionTimeout = original }()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	start := time.Now()
	err = SendHTML(&Config{
		Host: host, Port: port, User: "u@example.com", Password: "p",
		Recipients: []string{"u@example.com"},
	}, "subject", "<p>hi</p>")
	if err == nil {
		t.Fatal("expected deadline error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("SendHTML hung past session deadline: %v", elapsed)
	}
}
