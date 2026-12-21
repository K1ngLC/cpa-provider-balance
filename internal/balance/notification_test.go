package balance

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNotificationValidationDefaultsAndSecrets(t *testing.T) {
	settings, err := LoadSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Notifications.Method != "off" || settings.Notifications.Currency != "USD" ||
		settings.Notifications.MaxPerEpisode != 1 {
		t.Fatalf("通知默认值错误：%+v", settings.Notifications)
	}
	if err := ValidateNotifications(settings.Notifications); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []NotificationSettings{
		{Method: "sms", Currency: "USD", Threshold: "0", MaxPerEpisode: 1, Subject: "主题", Body: "正文"},
		{Method: "email", Currency: "usd", Threshold: "0", MaxPerEpisode: 1, Subject: "主题", Body: "正文"},
		{Method: "email", Currency: "USD", Threshold: "-1", MaxPerEpisode: 1, Subject: "主题", Body: "正文"},
		{Method: "email", Currency: "USD", Threshold: "1e2", MaxPerEpisode: 1, Subject: "主题", Body: "正文"},
		{Method: "email", Currency: "USD", Threshold: "0", MaxPerEpisode: 21, Subject: "主题", Body: "正文"},
		{Method: "email", Currency: "USD", Threshold: "0", MaxPerEpisode: 1, Subject: "主题\n注入", Body: "正文"},
		{Method: "email", Currency: "USD", Threshold: "0", MaxPerEpisode: 1, Subject: "主题", Body: "[password]"},
	} {
		if err := ValidateNotifications(invalid); err == nil {
			t.Fatalf("接受了无效通知设置：%+v", invalid)
		}
	}

	secret := "smtp-fixture-secret-7ff0"
	cfg, err := LoadSettings([]byte("balance:\n  notifications:\n    method: off\n  email:\n    server: smtp.example.invalid\n    port: 587\n    username: sender@example.invalid\n    password: " + secret + "\n    recipient: receiver@example.invalid\n    security: starttls\n"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(cfg.Email)
	if err != nil || strings.Contains(string(encoded), secret) {
		t.Fatal("邮箱设置不应通过 JSON 输出密码")
	}
	if err := ValidateNotifications(NotificationSettings{
		Method: "email", Currency: "USD", Threshold: "2", MaxPerEpisode: 1,
		Subject: "低余额提醒", Body: "[name] [url] [amount]",
	}); err != nil {
		t.Fatal(err)
	}
	if err := validateEmail(EmailSettings{Server: "smtp.example.invalid", Port: 587, Username: "sender@example.invalid",
		Recipient: "receiver@example.invalid", Security: "starttls"}, true); err == nil {
		t.Fatal("启用邮件通知时应要求 SMTP 密码")
	}
}

func TestNotificationAmountAndTemplate(t *testing.T) {
	daily, weekly := Decimal("4.50"), Decimal("3.25")
	result := &Result{
		Kind:                  "subscription",
		Wallets:               []Wallet{{Currency: "USD", Total: "5.00"}, {Currency: "CNY", Total: "0"}},
		Quota:                 &Window{Currency: "USD", Remaining: decimalPtr("4")},
		Windows:               []Window{{Currency: "USD", Remaining: &daily}, {Currency: "USD", Remaining: &weekly}},
		SubscriptionRemaining: decimalPtr("2.75"),
	}
	if got := notificationAmount(result, "USD"); got == nil || *got != "2.75" {
		t.Fatalf("应选择最低的匹配余额或额度：%v", got)
	}
	result.SubscriptionRemaining = nil
	if got := notificationAmount(result, "USD"); got == nil || *got != "3.25" {
		t.Fatal("应比较订阅周期的剩余额度")
	}
	if got := notificationAmount(result, "EUR"); got != nil {
		t.Fatalf("没有匹配币种时不应通知：%v", *got)
	}

	n := NotificationSettings{Currency: "USD", Subject: "[name] · [amount]", Body: "[name] @ [url] => [amount] [name]"}
	subject, body := renderNotification(n, "服务商\nB [url]", "https://api.example.invalid", "2.50")
	if subject != "服务商 B [url] · 2.50 USD" ||
		body != "服务商 B [url] @ https://api.example.invalid => 2.50 USD 服务商 B [url]" {
		t.Fatalf("通知模板变量替换错误：%q / %q", subject, body)
	}
}

func TestNotificationRetriesAndResetsAfterRecovery(t *testing.T) {
	cfg := Settings{
		General: General{IntervalMinutes: 30, TimeoutSeconds: 5, Concurrency: 1},
		Notifications: NotificationSettings{Method: "email", Currency: "USD", Threshold: "10",
			MaxPerEpisode: 2, Subject: "[name]", Body: "[amount]"},
		Email: EmailSettings{Server: "smtp.example.invalid", Port: 587, Username: "sender@example.invalid",
			Password: "fixture", Recipient: "receiver@example.invalid", Security: "starttls"},
	}
	svc := NewService(cfg)
	t.Cleanup(svc.Close)
	if err := svc.ReplaceRows([]Provider{{ID: "fixture", Name: "测试服务商", BaseURL: "https://api.example.invalid"}}); err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	svc.sendMail = func(context.Context, EmailSettings, string, string) error {
		if attempts.Add(1) == 1 {
			return errors.New("fixture mail failure")
		}
		return nil
	}
	result := &Result{Kind: "wallet", Wallets: []Wallet{{Currency: "USD", Total: "10"}}}
	invoke := func(value *Result) {
		t.Helper()
		svc.mu.Lock()
		svc.checkNotificationLocked(svc.rows["fixture"], value)
		svc.mu.Unlock()
	}
	settled := func(expected int) bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		entry := svc.rows["fixture"]
		return entry.notice.pending == nil && entry.notice.sent == expected
	}
	invoke(result)
	waitFor(t, func() bool { svc.mu.Lock(); defer svc.mu.Unlock(); return svc.rows["fixture"].notice.pending == nil })
	if got := svc.Snapshot().Providers[0].NotificationError; got != "fixture mail failure" {
		t.Fatalf("首次邮件失败应保留状态提示：%q", got)
	}
	invoke(result)
	waitFor(t, func() bool { return settled(1) })
	invoke(result)
	waitFor(t, func() bool { return settled(2) })
	invoke(result)
	if got := attempts.Load(); got != 3 {
		t.Fatalf("达到通知次数上限后又发信：%d", got)
	}
	invoke(&Result{Kind: "wallet", Wallets: []Wallet{{Currency: "USD", Total: "10.01"}}})
	waitFor(t, func() bool { return settled(0) })
	invoke(result)
	waitFor(t, func() bool { return settled(1) })
	if got := attempts.Load(); got != 4 {
		t.Fatalf("恢复后未重新开始通知计数：%d", got)
	}
}

func TestEmailPasswordPreservationValidationAndTestIsolation(t *testing.T) {
	cfg := Settings{
		General: General{IntervalMinutes: 30, TimeoutSeconds: 5, Concurrency: 1},
		Notifications: NotificationSettings{Method: "off", Currency: "USD", Threshold: "10", MaxPerEpisode: 1,
			Subject: "[name]", Body: "[amount]"},
		Email: EmailSettings{Server: "smtp.example.invalid", Port: 587, Username: "sender@example.invalid",
			Password: "saved-fixture-password", Recipient: "receiver@example.invalid", Security: "starttls"},
	}
	svc := NewService(cfg)
	t.Cleanup(svc.Close)
	in := EmailInput{Server: cfg.Email.Server, Port: cfg.Email.Port, Username: cfg.Email.Username,
		Recipient: cfg.Email.Recipient, Security: cfg.Email.Security}
	if err := svc.ValidateEmail(in); err != nil {
		t.Fatalf("省略密码时应沿用已保存的密码：%v", err)
	}
	in.Server = "smtp.other.invalid"
	if err := svc.ValidateEmail(in); err == nil || !strings.Contains(err.Error(), "重新填写密码") {
		t.Fatal("更换 SMTP 地址时应要求重新输入密码")
	}

	var sent atomic.Int32
	svc.sendMail = func(_ context.Context, email EmailSettings, subject, body string) error {
		sent.Add(1)
		if email.Password != "saved-fixture-password" || subject == "" || body == "" {
			return errors.New("mock received invalid test mail")
		}
		return nil
	}
	in.Server = cfg.Email.Server
	if err := svc.TestEmail(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if sent.Load() != 1 || svc.AlertSettings().Email.Password != "" || !svc.AlertSettings().PasswordConfigured {
		t.Fatal("测试邮件应使用已保存密码且读取设置不能返回密码明文")
	}
}

func TestDeliverSMTPStartTLSAndRedactsAuthFailure(t *testing.T) {
	certificateServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificate := certificateServer.TLS.Certificates[0]
	certificateServer.Close()
	roots := x509.NewCertPool()
	roots.AddCert(certificateServer.Certificate())
	settings := EmailSettings{Server: "127.0.0.1", Username: "sender@example.invalid",
		Password: "fixture-password-do-not-leak", Recipient: "receiver@example.invalid", Security: "starttls"}
	for _, authOK := range []bool{true, false} {
		name := "delivery"
		if !authOK {
			name = "redacted-auth-failure"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			port := listener.Addr().(*net.TCPAddr).Port
			accepted := make(chan string, 1)
			serverErr := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					serverErr <- err
					return
				}
				defer conn.Close()
				if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
					serverErr <- err
					return
				}
				tp := textproto.NewConn(conn)
				if err := tp.PrintfLine("220 fixture SMTP"); err != nil {
					serverErr <- err
					return
				}
				tlsConfig := &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}
				for {
					line, err := tp.ReadLine()
					if err != nil {
						serverErr <- err
						return
					}
					command, _, _ := strings.Cut(line, " ")
					switch strings.ToUpper(command) {
					case "EHLO":
						_ = tp.PrintfLine("250-fixture")
						_ = tp.PrintfLine("250-STARTTLS")
						_ = tp.PrintfLine("250 AUTH PLAIN")
					case "STARTTLS":
						_ = tp.PrintfLine("220 begin TLS")
						secure := tls.Server(conn, tlsConfig)
						if err := secure.Handshake(); err != nil {
							serverErr <- err
							return
						}
						tp = textproto.NewConn(secure)
					case "AUTH":
						if authOK {
							_ = tp.PrintfLine("235 authenticated")
						} else {
							_ = tp.PrintfLine("535 rejected")
							serverErr <- nil
							return
						}
					case "MAIL", "RCPT":
						_ = tp.PrintfLine("250 accepted")
					case "DATA":
						_ = tp.PrintfLine("354 send data")
						var message strings.Builder
						for {
							line, err := tp.ReadLine()
							if err != nil {
								serverErr <- err
								return
							}
							if line == "." {
								break
							}
							message.WriteString(strings.TrimPrefix(line, "."))
							message.WriteString("\r\n")
						}
						accepted <- message.String()
						_ = tp.PrintfLine("250 queued")
					case "QUIT":
						_ = tp.PrintfLine("221 bye")
						serverErr <- nil
						return
					default:
						_ = tp.PrintfLine("500 unsupported")
					}
				}
			}()
			settings.Port = port
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err = deliverSMTP(ctx, settings, "余额提醒", "[name] 当前余额 2.50 USD", roots)
			if !authOK {
				if err == nil || strings.Contains(err.Error(), settings.Password) {
					t.Fatalf("SMTP 鉴权失败应报脱敏错误：%v", err)
				}
				if serverError := <-serverErr; serverError != nil {
					t.Fatal(serverError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			message := <-accepted
			msg, err := mail.ReadMessage(strings.NewReader(message))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
			subject, decodeErr := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
			if err != nil || decodeErr != nil || subject != "余额提醒" || !strings.Contains(string(decoded), "[name] 当前余额 2.50 USD") {
				t.Fatal("测试 SMTP 未接收预期邮件内容")
			}
			select {
			case serverError := <-serverErr:
				if serverError != nil {
					t.Fatal(serverError)
				}
			case <-time.After(time.Second):
				t.Fatal("SMTP 会话未正常结束")
			}
		})
	}
}
