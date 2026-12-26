package balance

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var smtpLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
var templateToken = regexp.MustCompile("\\[[A-Za-z_][A-Za-z0-9_]*\\]")
var thresholdPattern = regexp.MustCompile("^[0-9]+(\\.[0-9]+)?$")

func ValidateNotifications(n NotificationSettings) error {
	if n.Method != "email" && n.Method != "off" {
		return errors.New("请选择关闭通知或邮箱通知")
	}
	if len(n.Threshold) > 72 || !thresholdPattern.MatchString(string(n.Threshold)) {
		return errors.New("金额阈值必须是大于或等于 0 的十进制数")
	}
	if n.MaxPerEpisode < 1 || n.MaxPerEpisode > 20 {
		return errors.New("每个供应商的通知次数须为 1 至 20 之间的整数")
	}
	if strings.TrimSpace(n.Subject) == "" || len([]rune(n.Subject)) > 160 || strings.ContainsAny(n.Subject, "\x00\r\n") {
		return errors.New("通知主题须为 1 至 160 个字符，不能换行")
	}
	if strings.TrimSpace(n.Body) == "" || len([]rune(n.Body)) > 4000 || strings.ContainsRune(n.Body, 0) {
		return errors.New("通知内容须为 1 至 4000 个字符")
	}
	for _, token := range templateToken.FindAllString(n.Subject+"\n"+n.Body, -1) {
		if token != "[name]" && token != "[url]" && token != "[amount]" {
			return errors.New("模板变量仅支持 [name]、[url] 和 [amount]")
		}
	}
	return nil
}

func (e EmailSettings) from() string {
	if e.Sender != "" {
		return e.Sender
	}
	return e.Username
}

func validMailbox(value string) bool {
	if len(value) > 254 || strings.ContainsAny(value, "\r\n\x00<>") {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Address == value
}

func validateEmail(e EmailSettings, requirePassword bool) error {
	if e.Server == "" || len(e.Server) > 253 {
		return errors.New("请填写 SMTP 服务器地址")
	}
	if net.ParseIP(e.Server) == nil {
		for _, label := range strings.Split(e.Server, ".") {
			if !smtpLabel.MatchString(label) {
				return errors.New("SMTP 服务器只填写主机名或 IP，不含协议和端口")
			}
		}
	}
	if e.Port < 1 || e.Port > 65535 {
		return errors.New("SMTP 端口须在 1 至 65535 之间")
	}
	if e.Security != "tls" && e.Security != "starttls" {
		return errors.New("请选择 TLS 或 STARTTLS 加密")
	}
	if strings.TrimSpace(e.Username) == "" || len(e.Username) > 254 || strings.ContainsAny(e.Username, "\x00\r\n") {
		return errors.New("请填写有效的邮箱账号")
	}
	if !validMailbox(e.from()) {
		return errors.New("账号不是邮箱地址时，请填写发件邮箱")
	}
	if !validMailbox(e.Recipient) {
		return errors.New("收件邮箱格式无效")
	}
	if requirePassword && e.Password == "" {
		return errors.New("请填写邮箱密码或 SMTP 授权码")
	}
	if len(e.Password) > 4096 || strings.ContainsAny(e.Password, "\x00\r\n") {
		return errors.New("邮箱密码格式无效")
	}
	return nil
}

// 管理端只读密码状态。保存时省略 password 代表沿用，显式空串代表清除。
type EmailInput struct {
	Server    string  `json:"server"`
	Port      int     `json:"port"`
	Username  string  `json:"username"`
	Recipient string  `json:"recipient"`
	Sender    string  `json:"sender"`
	Security  string  `json:"security"`
	Password  *string `json:"password,omitempty"`
}

type AlertSettings struct {
	Notifications      NotificationSettings `json:"notifications"`
	Email              EmailSettings        `json:"email"`
	PasswordConfigured bool                 `json:"passwordConfigured"`
	PersistenceError   string               `json:"persistenceError,omitempty"`
}

func (s *Service) AlertSettings() AlertSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.config.Email
	configured := e.Password != ""
	e.Password = ""
	return AlertSettings{
		Notifications: s.config.Notifications, Email: e,
		PasswordConfigured: configured, PersistenceError: s.notices.lastError,
	}
}

func (s *Service) ValidateAlert(n NotificationSettings) error {
	if err := ValidateNotifications(n); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n.Method == "email" && validateEmail(s.config.Email, true) != nil {
		return errors.New("请先在邮箱设置中保存完整的 SMTP 配置")
	}
	return nil
}

func (s *Service) emailLocked(input EmailInput, test bool) (EmailSettings, error) {
	prev := s.config.Email
	draft := EmailSettings{
		Server: input.Server, Port: input.Port, Username: input.Username,
		Recipient: input.Recipient, Sender: input.Sender, Security: input.Security,
	}
	if input.Password != nil {
		draft.Password = *input.Password
	} else {
		if prev.Password != "" && (prev.Server != draft.Server || prev.Port != draft.Port ||
			prev.Security != draft.Security || prev.Username != draft.Username) {
			return EmailSettings{}, errors.New("更换 SMTP 服务器、端口、加密方式或账号后，请重新填写密码")
		}
		draft.Password = prev.Password
	}
	if !test && draft.Password == "" && s.config.Notifications.Method == "email" {
		return EmailSettings{}, errors.New("清除密码前请先关闭邮箱通知")
	}
	return draft, validateEmail(draft, test || input.Password == nil || prev.Password == "")
}

func (s *Service) ValidateEmail(input EmailInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.emailLocked(input, false)
	return err
}

func (s *Service) TestEmail(ctx context.Context, input EmailInput) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	e, err := s.emailLocked(input, true)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if s.mailTesting || time.Since(s.mailTestAt) < manualCooldown {
		s.mu.Unlock()
		return errors.New("测试邮件发送中或间隔不足 5 秒，请稍后再试")
	}
	s.mailTesting, s.mailTestAt = true, time.Now()
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		s.mailTesting = false
		s.mu.Unlock()
	}()
	testCtx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	return s.sendMail(testCtx, e, "供应商余额 · 测试邮件", "收到这封邮件表示当前 SMTP 设置可用。测试不会保存设置，也不会计入余额通知次数。")
}

type notificationState struct {
	pending   *mailJob
	lastError string
}

type mailJob struct {
	cancel           context.CancelFunc
	queryFingerprint string
}

func (state *notificationState) stop() {
	if state.pending != nil {
		state.pending.cancel()
		state.pending = nil
	}
	state.lastError = ""
}

type noticeAmount struct {
	value    Decimal
	currency string
}

// 币种留空时直接比较所有金额，保留最低值对应的单位。请求频率等限制不参与比较。
func notificationCandidate(result *Result, currency string) *noticeAmount {
	var amount *noticeAmount
	consider := func(value *Decimal, unit string) {
		if value == nil || (currency != "" && currency != unit) {
			return
		}
		if amount == nil || ratio(*value).Cmp(ratio(amount.value)) < 0 {
			amount = &noticeAmount{value: *value, currency: unit}
		}
	}
	for i := range result.Wallets {
		consider(&result.Wallets[i].Total, result.Wallets[i].Currency)
	}
	if q := result.Quota; q != nil {
		consider(q.Remaining, q.Currency)
	}
	if result.Kind == "subscription" && !result.Unlimited {
		consider(result.SubscriptionRemaining, "USD")
		for _, window := range result.Windows {
			consider(window.Remaining, window.Currency)
		}
	}
	return amount
}

func notificationAmount(result *Result, currency string) *Decimal {
	if amount := notificationCandidate(result, currency); amount != nil {
		return &amount.value
	}
	return nil
}

func renderNotification(n NotificationSettings, name, base string, amount noticeAmount) (string, string) {
	safe := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r < 32 || r == 127 {
				return ' '
			}
			return r
		}, s)
	}
	formattedAmount := string(amount.value)
	if amount.currency != "" {
		formattedAmount += " " + amount.currency
	}
	replace := strings.NewReplacer("[name]", safe(name), "[url]", safe(base), "[amount]", formattedAmount)
	return replace.Replace(n.Subject), replace.Replace(n.Body)
}

// 只在查询成功、结果仍属于当前配置时调用。发送不占用余额查询的并发名额。
func (s *Service) checkNotificationLocked(entry *providerEntry, result *Result, key string) {
	n := s.config.Notifications
	if n.Method != "email" || result == nil {
		return
	}
	amount := notificationCandidate(result, "")
	if amount == nil {
		return
	}
	providerID := entry.provider.ID
	state := &entry.notice
	if ratio(amount.value).Cmp(ratio(n.Threshold)) > 0 {
		state.stop()
		s.notices.forget(providerID)
		s.notices.flush()
		return
	}
	cfg := s.config.Providers[providerID]
	query := notificationQueryFingerprint(entry.provider, cfg, key)
	rule := notificationRuleFingerprint(n)
	// 环境变量中的凭证可能在两次供应商同步之间变更。
	if state.pending != nil && state.pending.queryFingerprint != query {
		state.stop()
	}
	record := s.notices.records[providerID]
	if record.QueryFingerprint != query || record.RuleFingerprint != rule {
		s.notices.forget(providerID)
		record = notificationRecord{QueryFingerprint: query, RuleFingerprint: rule}
	}
	s.notices.flush()
	if state.pending != nil || record.Sent >= n.MaxPerEpisode {
		return
	}
	name := cfg.Alias
	if name == "" {
		name = entry.provider.Name
	}
	subject, body := renderNotification(n, name, entry.provider.BaseURL, *amount)
	email := s.config.Email
	ctx, cancel := context.WithCancel(s.ctx)
	job := &mailJob{cancel: cancel, queryFingerprint: query}
	state.pending = job
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		select {
		case s.mailSlots <- struct{}{}:
			defer func() { <-s.mailSlots }()
		case <-ctx.Done():
			return
		}
		sendCtx, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		err := s.sendMail(sendCtx, email, subject, body)
		s.mu.Lock()
		defer s.mu.Unlock()
		if state.pending != job {
			return
		}
		state.pending = nil
		if err != nil {
			state.lastError = err.Error()
			return
		}
		state.lastError = ""
		record.Sent++
		record.LastSentAt = time.Now().UTC()
		s.notices.records[providerID] = record
		s.notices.dirty = true
		s.notices.flush()
	}()
}

// 支持部分邮箱仅提供的 AUTH LOGIN。只有在证书验证通过后才进入认证。
type loginAuth struct {
	user, password string
	step           int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("SMTP 连接未加密")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.password), nil
	default:
		return nil, errors.New("SMTP 登录响应异常")
	}
}

func sendSMTP(ctx context.Context, settings EmailSettings, subject, body string) error {
	return deliverSMTP(ctx, settings, subject, body, nil)
}

func deliverSMTP(ctx context.Context, e EmailSettings, subject, body string, roots *x509.CertPool) error {
	if err := validateEmail(e, true); err != nil {
		return err
	}
	if strings.ContainsAny(subject, "\r\n\x00") || len(subject) > 4096 || len(body) > 128<<10 {
		return errors.New("渲染后的通知主题或正文无效，请缩短模板")
	}
	address := net.JoinHostPort(e.Server, strconv.Itoa(e.Port))
	dialer := net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return errors.New("无法连接 SMTP 服务器，请核对地址、端口和网络")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return errors.New("无法设置 SMTP 连接超时")
	}
	config := &tls.Config{ServerName: e.Server, MinVersion: tls.VersionTLS12, RootCAs: roots}
	transport := conn
	if e.Security == "tls" {
		secure := tls.Client(conn, config)
		if err := secure.HandshakeContext(ctx); err != nil {
			return errors.New("TLS 握手失败，请核对端口、加密方式和服务器证书")
		}
		transport = secure
	}
	client, err := smtp.NewClient(transport, e.Server)
	if err != nil {
		return errors.New("SMTP 服务器未响应或问候失败，请核对端口和加密方式")
	}
	defer client.Close()
	if e.Security == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP 服务器未提供 STARTTLS 加密")
		}
		if err := client.StartTLS(config); err != nil {
			return errors.New("STARTTLS 握手失败，请核对加密方式和服务器证书")
		}
	}

	_, methods := client.Extension("AUTH")
	mechanisms := strings.Fields(strings.ToUpper(methods))
	var auth smtp.Auth
	switch {
	case slices.Contains(mechanisms, "PLAIN"):
		auth = smtp.PlainAuth("", e.Username, e.Password, e.Server)
	case slices.Contains(mechanisms, "LOGIN"):
		auth = &loginAuth{user: e.Username, password: e.Password}
	default:
		return errors.New("SMTP 服务器未提供支持的账号认证方式（PLAIN 或 LOGIN）")
	}
	if err := client.Auth(auth); err != nil {
		return errors.New("SMTP 身份验证失败，请核对账号、密码或授权码")
	}
	if err := client.Mail(e.from()); err != nil {
		return errors.New("SMTP 服务器拒绝发件地址，请核对发件邮箱")
	}
	if err := client.Rcpt(e.Recipient); err != nil {
		return errors.New("SMTP 服务器拒绝收件地址，请核对收件邮箱")
	}
	writer, err := client.Data()
	if err != nil {
		return errors.New("SMTP 服务器拒绝接收邮件内容")
	}
	// 每行折叠编码，兼容只接收 7 位正文的 SMTP 服务器。
	header := fmt.Sprintf("Date: %s\r\nFrom: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		time.Now().Format(time.RFC1123Z), e.from(), e.Recipient, mime.BEncoding.Encode("UTF-8", subject))
	if _, err := writer.Write([]byte(header)); err != nil {
		return errors.New("发送邮件头失败，请检查 SMTP 连接")
	}
	encoder := quotedprintable.NewWriter(writer)
	if _, err := encoder.Write([]byte(body)); err != nil || encoder.Close() != nil {
		return errors.New("发送邮件正文失败，请检查 SMTP 连接")
	}
	if err := writer.Close(); err != nil {
		return errors.New("SMTP 服务器未确认接收邮件，请检查发送限制或连接状态")
	}
	// DATA 已被接收，退出连接失败不应导致重复发信。
	_ = client.Quit()
	return nil
}
