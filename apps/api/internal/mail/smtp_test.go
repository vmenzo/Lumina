package mail

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

var smtpTestCertificate tls.Certificate

func TestMain(m *testing.M) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "SMTP test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		panic(err)
	}
	smtpTestCertificate = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	file, err := os.CreateTemp("", "lumina-smtp-test-ca-*.pem")
	if err != nil {
		panic(err)
	}
	if err := pem.Encode(file, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		panic(err)
	}
	_ = file.Close()
	// Trust only this local test CA in this package's process, never skip verification.
	_ = os.Setenv("SSL_CERT_FILE", file.Name())
	code := m.Run()
	_ = os.Remove(file.Name())
	os.Exit(code)
}

type smtpCapture struct{ auth, from, to, data string }
type smtpFixture struct {
	settings Settings
	done     chan smtpCapture
	listener net.Listener
}

func startSMTP(t *testing.T, mode, failure string) *smtpFixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	fixture := &smtpFixture{settings: Settings{Enabled: true, Host: "127.0.0.1", Port: port, Encryption: mode, From: "sender@example.test"}, done: make(chan smtpCapture, 1), listener: listener}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		capture := smtpCapture{}
		defer func() { fixture.done <- capture }()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if mode == "tls" {
			conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{smtpTestCertificate}, MinVersion: tls.VersionTLS12})
		}
		if failure == "stall" {
			_, _ = bufio.NewReader(conn).ReadString('\n')
			return
		}
		reader := bufio.NewReader(conn)
		send := func(line string) { _, _ = fmt.Fprint(conn, line+"\r\n") }
		send("220 test ESMTP")
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "EHLO"):
				send("250-test")
				if failure != "no-starttls" {
					send("250-STARTTLS")
				}
				send("250 AUTH PLAIN")
			case line == "STARTTLS":
				send("220 ready")
				secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{smtpTestCertificate}, MinVersion: tls.VersionTLS12})
				if err := secure.Handshake(); err != nil {
					return
				}
				conn = secure
				reader = bufio.NewReader(conn)
			case strings.HasPrefix(line, "AUTH PLAIN "):
				decoded, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "AUTH PLAIN "))
				capture.auth = string(decoded)
				if failure == "auth" {
					send("535 rejected private-password")
				} else {
					send("235 authenticated")
				}
			case strings.HasPrefix(line, "MAIL FROM:"):
				capture.from = line
				if failure == "sender" {
					send("550 rejected private-password")
				} else {
					send("250 sender OK")
				}
			case strings.HasPrefix(line, "RCPT TO:"):
				capture.to = line
				if failure == "recipient" {
					send("550 rejected private-password")
				} else {
					send("250 recipient OK")
				}
			case line == "DATA":
				send("354 send content")
				for {
					part, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					if part == ".\r\n" {
						break
					}
					capture.data += part
				}
				if failure == "data" {
					send("554 rejected private-password")
				} else {
					send("250 accepted")
				}
			case line == "QUIT":
				send("221 bye")
				return
			default:
				send("250 OK")
			}
		}
	}()
	return fixture
}

func TestSendHTMLTLSAndSTARTTLS(t *testing.T) {
	for _, mode := range []string{"tls", "starttls", "auto", "none"} {
		t.Run(mode, func(t *testing.T) {
			fixture := startSMTP(t, mode, "")
			if mode != "none" {
				fixture.settings.Username = "sender@example.test"
				fixture.settings.Password = "private-password"
			}
			if err := SendHTML(context.Background(), fixture.settings, "recipient@example.test", "测试邮件", "<p>你好</p>"); err != nil {
				t.Fatal(err)
			}
			capture := <-fixture.done
			if !strings.Contains(capture.to, "recipient@example.test") || !strings.Contains(capture.from, "sender@example.test") || !strings.Contains(capture.data, "<p>你好</p>") || !strings.Contains(capture.data, "=?utf-8?b?") {
				t.Fatalf("invalid mail envelope or content: %+v", capture)
			}
			if mode != "none" && capture.auth != "\x00sender@example.test\x00private-password" {
				t.Fatal("credentials missing")
			}
		})
	}
}

func TestSendHTMLFailures(t *testing.T) {
	for _, failure := range []string{"auth", "sender", "recipient", "data", "no-starttls"} {
		t.Run(failure, func(t *testing.T) {
			fixture := startSMTP(t, "starttls", failure)
			fixture.settings.Username = "sender@example.test"
			fixture.settings.Password = "private-password"
			err := SendHTML(context.Background(), fixture.settings, "recipient@example.test", "Test", "body")
			if err == nil || strings.Contains(err.Error(), "private-password") {
				t.Fatalf("expected sanitized failure, got %v", err)
			}
			if failure == "data" && !strings.Contains(err.Error(), "接收确认") {
				t.Fatal("DATA rejection must not be reported as success")
			}
			<-fixture.done
		})
	}
}

func TestDeadlineCoversSMTPGreeting(t *testing.T) {
	fixture := startSMTP(t, "none", "stall")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := SendHTML(ctx, fixture.settings, "recipient@example.test", "Test", "body")
	if err == nil || !strings.Contains(err.Error(), "超时") || time.Since(started) > time.Second {
		t.Fatalf("greeting must respect deadline: %v", err)
	}
	<-fixture.done
}

func TestRejectsHeaderInjectionAndDisabledDelivery(t *testing.T) {
	settings := Settings{Enabled: true, Host: "127.0.0.1", Port: 1, Encryption: "none", From: "sender@example.test"}
	if err := SendHTML(context.Background(), settings, "recipient@example.test\r\nBcc: victim@example.test", "Test", "body"); err == nil || !strings.Contains(err.Error(), "邮箱") {
		t.Fatal("recipient injection not rejected before dial")
	}
	settings.Enabled = false
	if err := SendHTML(context.Background(), settings, "recipient@example.test", "Test", "body"); err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatal("disabled delivery allowed")
	}
}
