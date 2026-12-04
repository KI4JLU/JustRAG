// Package mailer sends the app's plain-text e-mail (notification mail,
// address confirmations, setup and reset links of local accounts) through the
// SMTP server configured with SMTP_*.
package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/config"
)

// Mailer sends one plain-text message.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// SMTP sends through the configured SMTP server with the standard
// library's net/smtp: one connection per message, plain text, UTF-8.
type SMTP struct {
	cfg config.SMTPConfig
}

var _ Mailer = (*SMTP)(nil)

// NewSMTP returns a mailer for cfg, or nil when e-mail is off. Callers that
// keep it as a Mailer check for nil first: a nil *SMTP in an interface is
// not a nil interface.
func NewSMTP(cfg config.SMTPConfig) *SMTP {
	if !cfg.Enabled() {
		return nil
	}
	return &SMTP{cfg: cfg}
}

// smtpTimeout bounds one whole delivery: dial, handshake and every command.
const smtpTimeout = 30 * time.Second

// Error is a failed Send: the stage that failed and its cause. Its text is
// safe to log anywhere (a worker log, an asynq retry record): the stage and
// the numeric SMTP reply code only, never the cause's text, because a relay
// can echo the message (a link, a token) in its reply. The cause stays
// reachable through Unwrap for code that needs it.
type Error struct {
	Stage string // e.g. "dial", "rcpt to", "data"
	Err   error
}

func (e *Error) Error() string {
	if _, code := Diagnose(e); code != 0 {
		return fmt.Sprintf("smtp %s: reply %d", e.Stage, code)
	}
	return "smtp " + e.Stage + " failed"
}

func (e *Error) Unwrap() error { return e.Err }

func stageError(stage string, err error) error { return &Error{Stage: stage, Err: err} }

// Diagnose returns what of a Send error is safe to log: the stage that
// failed and the SMTP reply code (0 when the server sent none, e.g. a dial
// timeout). Never the reply text.
func Diagnose(err error) (stage string, code int) {
	var se *Error
	if errors.As(err, &se) {
		stage = se.Stage
	}
	var te *textproto.Error
	if errors.As(err, &te) {
		code = te.Code
	}
	return stage, code
}

// errNoStartTLS is returned when SMTP_TLS=starttls and the server does not
// offer STARTTLS: the mail is never sent in the clear by accident.
var errNoStartTLS = errors.New("smtp: server does not offer STARTTLS")

// Send implements Mailer.
//
// SMTP_TLS selects the transport: "tls" dials TLS directly (port 465),
// "starttls" (the default) requires an upgrade, "none" stays plain. net/smtp
// refuses AUTH PLAIN over a plain connection to anything but localhost, so
// "none" with credentials only works against a local relay.
func (m *SMTP) Send(ctx context.Context, to, subject, body string) error {
	from, err := mail.ParseAddress(m.cfg.From)
	if err != nil {
		return stageError("from", err)
	}
	rcpt, err := mail.ParseAddress(to)
	if err != nil {
		return stageError("to", err)
	}
	msg, err := buildMessage(from, rcpt, subject, body, time.Now())
	if err != nil {
		return stageError("message", err)
	}

	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	tlsCfg := &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	if m.cfg.TLS == "tls" {
		d := tls.Dialer{Config: tlsCfg}
		conn, err = d.DialContext(ctx, "tcp", addr)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return stageError("dial", err)
	}
	// net/smtp has no context: the deadline bounds every read and write,
	// and a cancelled ctx (worker shutdown) closes the connection.
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return stageError("greeting", err)
	}
	defer func() { _ = c.Close() }()

	if host, err := os.Hostname(); err == nil && host != "" {
		if err := c.Hello(host); err != nil {
			return stageError("ehlo", err)
		}
	}
	if m.cfg.TLS != "tls" && m.cfg.TLS != "none" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return stageError("starttls", errNoStartTLS)
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return stageError("starttls", err)
		}
	}
	if m.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
			return stageError("auth", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return stageError("mail from", err)
	}
	if err := c.Rcpt(rcpt.Address); err != nil {
		return stageError("rcpt to", err)
	}
	w, err := c.Data()
	if err != nil {
		return stageError("data", err)
	}
	if _, err := w.Write(msg); err != nil {
		return stageError("write", err)
	}
	if err := w.Close(); err != nil {
		return stageError("send", err)
	}
	// The server accepted the message with the reply to DATA; a failing
	// QUIT must not make asynq send it again.
	_ = c.Quit()
	return nil
}

// buildMessage renders an RFC 5322 plain-text message. Header values come
// from parsed addresses and a Q-encoded one-line subject, so no value can
// add a header; the body is quoted-printable with CRLF line ends (net/smtp
// adds the dot-stuffing).
func buildMessage(from, to *mail.Address, subject, body string, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	header := func(k, v string) {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	header("From", from.String())
	header("To", to.String())
	header("Subject", mime.QEncoding.Encode("utf-8", oneLine(subject)))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+rand.Text()+"@"+addressDomain(from.Address)+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(body)); err != nil {
		return nil, fmt.Errorf("encode mail body: %w", err)
	}
	if err := qp.Close(); err != nil {
		return nil, fmt.Errorf("encode mail body: %w", err)
	}
	return b.Bytes(), nil
}

// oneLine strips line breaks so a value cannot add mail headers through the
// subject (the subject is also Q-encoded, this keeps it readable).
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// addressDomain is the part after the last @ (for the Message-ID).
func addressDomain(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 && i < len(addr)-1 {
		return addr[i+1:]
	}
	return "localhost"
}
