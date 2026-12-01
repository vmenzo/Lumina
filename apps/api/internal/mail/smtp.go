package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// SendHTML uses a bounded, cancelable connection for every stage of delivery.
// Provider error text is never exposed: SMTP servers can echo credentials.
func SendHTML(ctx context.Context, settings Settings, to, subject, htmlBody string) error {
	if !settings.Enabled {
		return errors.New("SMTP 邮件服务未启用，请在管理后台的 SMTP 邮件配置中设置")
	}
	settings, err := settings.Apply(SettingsUpdate{})
	if err != nil {
		return err
	}
	if err := ValidateAddress(to); err != nil {
		return errors.New("测试或收件邮箱格式不正确")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	addr := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return deliveryError(ctx, "连接", err)
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	mode := settings.Encryption
	if mode == "auto" {
		if settings.Port == 465 {
			mode = "tls"
		} else {
			mode = "starttls"
		}
	}
	tlsConfig := &tls.Config{ServerName: settings.Host, MinVersion: tls.VersionTLS12}
	var smtpConn net.Conn = conn
	if mode == "tls" {
		secure := tls.Client(conn, tlsConfig)
		if err := secure.HandshakeContext(ctx); err != nil {
			return deliveryError(ctx, "TLS 握手（请检查证书和加密方式）", err)
		}
		smtpConn = secure
	}
	client, err := smtp.NewClient(smtpConn, settings.Host)
	if err != nil {
		return deliveryError(ctx, "服务器问候", err)
	}
	defer client.Close()
	if mode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP 服务器不支持 STARTTLS，请核对端口和加密方式")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return deliveryError(ctx, "STARTTLS 握手（请检查证书和加密方式）", err)
		}
	}
	if settings.Username != "" {
		if ok, _ := client.Extension("AUTH"); !ok {
			return errors.New("SMTP 服务器不支持账号认证，请核对服务器配置")
		}
		if err := client.Auth(smtp.PlainAuth("", settings.Username, settings.Password, settings.Host)); err != nil {
			return deliveryError(ctx, "认证（请检查账号、密码或邮箱授权码）", err)
		}
	}
	if err := client.Mail(settings.Sender()); err != nil {
		return deliveryError(ctx, "发件人校验", err)
	}
	if err := client.Rcpt(to); err != nil {
		return deliveryError(ctx, "收件人校验", err)
	}
	wc, err := client.Data()
	if err != nil {
		return deliveryError(ctx, "邮件内容提交", err)
	}
	message := strings.Join([]string{
		fmt.Sprintf("From: %s <%s>", mime.BEncoding.Encode("utf-8", "Lumina 光匣"), settings.Sender()),
		"To: " + to,
		"Subject: " + mime.BEncoding.Encode("utf-8", subject),
		"Date: " + time.Now().Format(time.RFC1123Z),
		"MIME-Version: 1.0", `Content-Type: text/html; charset="UTF-8"`, "", htmlBody,
	}, "\r\n")
	if _, err := wc.Write([]byte(message)); err != nil {
		return deliveryError(ctx, "邮件内容发送", err)
	}
	if err := wc.Close(); err != nil {
		return deliveryError(ctx, "邮件接收确认", err)
	}
	// DATA acceptance is the delivery result. A failed QUIT must not cause
	// clients to retry and send duplicate messages after acceptance.
	_ = client.Quit()
	return nil
}

func deliveryError(ctx context.Context, stage string, err error) error {
	var netErr net.Error
	if ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		return fmt.Errorf("SMTP %s超时或请求已取消，请检查网络及端口", stage)
	}
	var smtpErr *textproto.Error
	if errors.As(err, &smtpErr) {
		return fmt.Errorf("SMTP %s失败（状态码 %d）", stage, smtpErr.Code)
	}
	return fmt.Errorf("SMTP %s失败，请检查服务器、端口、网络和加密方式", stage)
}
