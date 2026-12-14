package server

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"ycode-platform/internal/npf"
)

// E-mail (ycode platform.md "注册设置"): the console's SMTP server sends the sign-up verification and the password
// reset links. Tokens are 24 random bytes, kept as their hash, one use: verify 24 hours, reset 1 hour.

const (
	verifyTTL   = 24 * time.Hour
	resetTTL    = time.Hour
	mailTimeout = 15 * time.Second
)

var (
	mailPerAcct    = rate{3, 10 * time.Minute} // mails to one account: 3 at once, then one each 10 minutes
	errMailNotSet  = errors.New("no SMTP server set")
	errMailAddress = errors.New("not an e-mail address")
)

func okEmail(e string) bool {
	at := strings.LastIndexByte(e, '@')
	return at > 0 && at < len(e)-3 && strings.Contains(e[at:], ".") && !strings.ContainsAny(e, " \t\r\n<>,;\"") && len(e) <= 128
}

func (s *Server) settings() Settings {
	var x Settings
	s.store.Do(func(st *State) bool { x = st.Settings; return false })
	return x
}

func mailReady(c SMTPConf) bool { return c.Host != "" && c.From != "" }

// verifyRequired: sign-up wants a confirmed e-mail (and the platform can send it)
func (s *Server) verifyRequired() bool {
	x := s.settings()
	return x.EmailVerify && mailReady(x.SMTP)
}

// sendMail: one plain-text message through the configured server
func (s *Server) sendMail(to, subject, body string) error {
	c := s.settings().SMTP
	if !mailReady(c) {
		return errMailNotSet
	}
	if !okEmail(to) {
		return errMailAddress
	}
	port := c.Port
	if port == 0 {
		port = 587
		if c.TLS == "tls" {
			port = 465
		}
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	tconf := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	d := &net.Dialer{Timeout: mailTimeout}
	if c.TLS == "tls" {
		conn, err = tls.DialWithDialer(d, "tcp", addr, tconf)
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(2 * mailTimeout))
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer cl.Close()
	if c.TLS != "tls" && c.TLS != "none" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server offers no STARTTLS (set TLS to none to send in the clear)")
		}
		if err := cl.StartTLS(tconf); err != nil {
			return err
		}
	}
	if c.User != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.User, c.Pass, c.Host)); err != nil {
			return err
		}
	}
	from := c.From
	if i := strings.IndexByte(from, '<'); i >= 0 { // "Name <addr>"
		from = strings.TrimSuffix(from[i+1:], ">")
	}
	if err := cl.Mail(from); err != nil {
		return err
	}
	if err := cl.Rcpt(to); err != nil {
		return err
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	msg := "From: " + c.From + "\r\nTo: " + to + "\r\nSubject: " + mimeWord(subject) + "\r\nDate: " + time.Now().Format(time.RFC1123Z) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n")
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

// mimeWord: a header value that may hold non-ASCII text (RFC 2047, base64)
func mimeWord(s string) string {
	for _, r := range s {
		if r > 126 {
			return "=?utf-8?b?" + b64std(s) + "?="
		}
	}
	return s
}

func (s *Server) makeToken(kind, acct string, ttl time.Duration) string {
	var b [24]byte
	npf.Random(b[:])
	tok := npf.B64(b[:])
	s.store.Do(func(st *State) bool {
		for h, t := range st.Tokens { // one live token of a kind per account
			if t.Kind == kind && t.Account == acct {
				delete(st.Tokens, h)
			}
		}
		st.Tokens[hashToken(tok)] = &TokenRec{Kind: kind, Account: acct, Expires: nowS() + int64(ttl.Seconds())}
		return true
	})
	return tok
}

// takeToken: the account a link's token stands for, consumed ("" none)
func (s *Server) takeToken(kind, tok string) string {
	if tok == "" || len(tok) > 100 {
		return ""
	}
	h, acct := hashToken(tok), ""
	s.store.Do(func(st *State) bool {
		t := st.Tokens[h]
		if t == nil || t.Kind != kind {
			return false
		}
		delete(st.Tokens, h)
		if t.Expires > nowS() {
			acct = t.Account
		}
		return true
	})
	return acct
}

var mailText = map[string]map[string]string{
	"en": {
		"verify_subject": "Confirm your e-mail for %s",
		"verify_body":    "Hello %s,\n\nConfirm your e-mail address for your account on %s by opening this link (valid for 24 hours):\n\n%s\n\nIf you did not sign up, ignore this message.\n",
		"reset_subject":  "Reset your password on %s",
		"reset_body":     "Hello %s,\n\nSomeone asked to reset the password of your account on %s. To choose a new one, open this link (valid for an hour):\n\n%s\n\nIf it was not you, ignore this message: your password stays as it is.\n",
		"test_subject":   "A test message from %s",
		"test_body":      "This is a test message from the platform %s: its SMTP settings work.\n",
	},
	"zh": {
		"verify_subject": "确认你在 %s 的邮箱",
		"verify_body":    "%s，你好：\n\n请打开下面的链接，确认你在 %s 的账号邮箱（24 小时内有效）：\n\n%s\n\n如果你没有注册过，请忽略这封邮件。\n",
		"reset_subject":  "重置你在 %s 的密码",
		"reset_body":     "%s，你好：\n\n有人要重置你在 %s 的账号密码。要设置新密码，请打开下面的链接（1 小时内有效）：\n\n%s\n\n如果不是你本人，请忽略这封邮件，你的密码不会改变。\n",
		"test_subject":   "来自 %s 的测试邮件",
		"test_body":      "这是平台 %s 发出的测试邮件：它的 SMTP 设置可以用。\n",
	},
}

func mailT(lang, key string) string {
	if m, ok := mailText[lang]; ok {
		return m[key]
	}
	return mailText["en"][key]
}

// mailLink: send the verification or reset link of the account (base: the site's address as the browser saw it)
func (s *Server) mailLink(kind, acct, base, lang string) error {
	var a AccountRec
	s.store.Do(func(st *State) bool {
		if x := st.Accounts[acct]; x != nil {
			a = *x
		}
		return false
	})
	if a.ID == "" || a.Email == "" {
		return errMailAddress
	}
	if !s.lim.allow("mail:"+acct, mailPerAcct) {
		return errRate
	}
	ttl, path := verifyTTL, "/verify?token="
	if kind == "reset" {
		ttl, path = resetTTL, "/reset?token="
	}
	tok := s.makeToken(kind, acct, ttl)
	name := s.keys.Name
	subject := fmt.Sprintf(mailT(lang, kind+"_subject"), name)
	body := fmt.Sprintf(mailT(lang, kind+"_body"), a.Name, name, base+path+tok)
	return s.sendMail(a.Email, subject, body)
}

var errRate = errors.New("too many")

func b64std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
