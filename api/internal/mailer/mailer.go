// Package mailer sends PreBell's few transactional emails (sign-up and reset codes).
//
//   - local: Mailpit's HTTP send API (the inbox bundled with local Supabase, http://127.0.0.1:54324;
//     its SMTP port is not published). If Mailpit cannot be reached the message is written to the
//     API log instead — local mode only.
//   - prod:  SMTP (SMTP_HOST / SMTP_PORT / SMTP_USER / SMTP_PASS / SMTP_FROM).
package mailer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

type Message struct {
	To      string
	Subject string
	Text    string
}

type Sender interface {
	Send(ctx context.Context, m Message) error
}

// ---- Mailpit (local) ----

// Mailpit posts to POST {BaseURL}/api/v1/send (Mailpit >= 1.18), body
// {"From":{"Email","Name"},"To":[{"Email"}],"Subject","Text"}; the answer is {"ID":"..."}.
type Mailpit struct {
	BaseURL string // e.g. http://127.0.0.1:54324
	From    string
	Client  *http.Client
	// LogFallback writes the message to the log when Mailpit is unreachable (local mode only).
	LogFallback bool
	Log         *slog.Logger
}

type mailpitAddr struct {
	Email string `json:"Email"`
	Name  string `json:"Name,omitempty"`
}

func (m *Mailpit) Send(ctx context.Context, msg Message) error {
	err := m.send(ctx, msg)
	if err != nil && m.LogFallback {
		log := m.Log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("mailer: Mailpit unavailable, message written to log (local mode)",
			"err", err.Error(), "to", msg.To, "subject", msg.Subject, "text", msg.Text)
		return nil
	}
	return err
}

func (m *Mailpit) send(ctx context.Context, msg Message) error {
	from, err := mail.ParseAddress(m.From)
	if err != nil {
		return fmt.Errorf("mailer: bad From %q: %w", m.From, err)
	}
	body, _ := json.Marshal(map[string]any{
		"From":    mailpitAddr{Email: from.Address, Name: from.Name},
		"To":      []mailpitAddr{{Email: msg.To}},
		"Subject": msg.Subject,
		"Text":    msg.Text,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.BaseURL, "/")+"/api/v1/send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c := m.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		ID    string `json:"ID"`
		Error string `json:"Error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK || out.ID == "" {
		return fmt.Errorf("mailer: mailpit http %d %s", resp.StatusCode, out.Error)
	}
	return nil
}

// ---- SMTP (prod) ----

type SMTP struct {
	Host string
	Port string // 465 = implicit TLS; anything else = STARTTLS when offered (587)
	User string
	Pass string
	From string
}

func (s *SMTP) Send(ctx context.Context, msg Message) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return fmt.Errorf("mailer: bad SMTP_FROM: %w", err)
	}
	if strings.ContainsAny(msg.To, "\r\n") || strings.ContainsAny(msg.Subject, "\r\n") {
		return fmt.Errorf("mailer: header injection refused")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		from.String(), msg.To, msg.Subject, time.Now().Format(time.RFC1123Z), strings.ReplaceAll(msg.Text, "\n", "\r\n"))
	addr := net.JoinHostPort(s.Host, s.Port)
	var auth smtp.Auth
	if s.User != "" {
		auth = smtp.PlainAuth("", s.User, s.Pass, s.Host)
	}
	if s.Port != "465" {
		return smtp.SendMail(addr, auth, from.Address, []string{msg.To}, []byte(b.String()))
	}
	d := &tls.Dialer{Config: &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(msg.To); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(b.String())); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
