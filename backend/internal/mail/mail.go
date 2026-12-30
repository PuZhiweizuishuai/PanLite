// Package mail 提供 SMTP 邮件发送能力（支持隐式 SSL/TLS 与 STARTTLS 两种连接方式）。
// 配置由调用方按次提供（支持管理后台修改后热生效），不依赖第三方库。
package mail

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

const defaultTimeout = 15 * time.Second

// Config 是 SMTP 邮箱配置。
type Config struct {
	Enabled  bool
	Host     string
	Port     int
	User     string
	Password string
	From     string
	FromName string
	// SSL 为 true 时直接使用隐式 TLS 连接（常见于 465 端口）；false 时按服务器能力使用 STARTTLS（常见于 587 端口）。
	SSL bool
}

// Message 是一封纯文本邮件。
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender 是邮件发送接口（测试可替换为假实现）。
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// ConfigProvider 按请求上下文返回当前生效的 SMTP 配置（管理后台修改后即时生效）。
type ConfigProvider func(ctx context.Context) Config

// SMTPSender 是基于 net/smtp 的邮件发送实现。
type SMTPSender struct {
	provider ConfigProvider
	timeout  time.Duration
}

// NewSMTPSender 创建 SMTP 发送器。
func NewSMTPSender(provider ConfigProvider) *SMTPSender {
	return &SMTPSender{provider: provider, timeout: defaultTimeout}
}

// Send 发送一封纯文本邮件（UTF-8，Base64 正文）。
func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	if s == nil || s.provider == nil {
		return errors.New("邮件发送器未初始化")
	}
	cfg := s.provider(ctx)
	if !cfg.Enabled {
		return errors.New("邮件服务未开启")
	}
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return errors.New("SMTP 服务器地址未配置")
	}
	port := cfg.Port
	if port <= 0 || port > 65535 {
		return fmt.Errorf("SMTP 端口无效: %d", cfg.Port)
	}
	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = strings.TrimSpace(cfg.User)
	}
	if _, err := netmail.ParseAddress(from); err != nil {
		return fmt.Errorf("发件人邮箱无效: %w", err)
	}
	toAddr := strings.TrimSpace(msg.To)
	if _, err := netmail.ParseAddress(toAddr); err != nil {
		return fmt.Errorf("收件人邮箱无效: %w", err)
	}

	timeout := s.timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	var err error
	if cfg.SSL {
		dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: timeout}, Config: tlsCfg}
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	} else {
		dialer := &net.Dialer{Timeout: timeout}
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败: %w", err)
	}
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("初始化 SMTP 会话失败: %w", err)
	}
	defer func() { _ = client.Close() }()

	if !cfg.SSL {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("STARTTLS 握手失败: %w", err)
			}
		}
	}
	if cfg.User != "" {
		if err := client.Auth(smtp.PlainAuth("", cfg.User, cfg.Password, host)); err != nil {
			return fmt.Errorf("SMTP 认证失败: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("设置发件人失败: %w", err)
	}
	if err := client.Rcpt(toAddr); err != nil {
		return fmt.Errorf("设置收件人失败: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("开始写入邮件内容失败: %w", err)
	}
	if _, err := w.Write(buildMessage(cfg.FromName, from, toAddr, msg.Subject, msg.Body)); err != nil {
		_ = w.Close()
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("提交邮件内容失败: %w", err)
	}
	_ = client.Quit()
	return nil
}

// buildMessage 组装符合 MIME 规范的纯文本邮件内容（中文主题使用 RFC 2047 编码）。
func buildMessage(fromName, from, to, subject, body string) []byte {
	var b strings.Builder
	if name := strings.TrimSpace(fromName); name != "" {
		b.WriteString("From: " + mime.QEncoding.Encode("UTF-8", name) + " <" + from + ">\r\n")
	} else {
		b.WriteString("From: <" + from + ">\r\n")
	}
	b.WriteString("To: <" + to + ">\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("UTF-8", subject) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + "\r\n")
		encoded = encoded[76:]
	}
	if encoded != "" {
		b.WriteString(encoded + "\r\n")
	}
	return []byte(b.String())
}
