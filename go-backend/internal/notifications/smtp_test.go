package notifications

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/config"
)

func TestBuildMessage(t *testing.T) {
	from := &mail.Address{Name: "JLU RAG", Address: "rag@example.org"}
	to := &mail.Address{Address: "jane@example.org"}
	body := "Neue Dokumente in „Prüfung“.\nZweite Zeile."
	msg, err := buildMessage(from, to, "Thema „Prüfung“\r\nBcc: evil@example.org", body, time.Unix(0, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	raw := string(msg)
	head, encoded, ok := strings.Cut(raw, "\r\n\r\n")
	if !ok {
		t.Fatalf("no header/body separator in %q", raw)
	}
	// The injected line break is folded into the encoded subject, so the
	// header block has exactly the eight headers written.
	if n := strings.Count(head, "\r\n") + 1; n != 8 {
		t.Fatalf("header lines = %d, want 8:\n%s", n, head)
	}
	if strings.Contains(head, "\nBcc:") {
		t.Fatalf("subject added a header:\n%s", head)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Thema „Prüfung“ Bcc: evil@example.org"; subject != want {
		t.Errorf("subject = %q, want %q", subject, want)
	}
	if got := parsed.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("content-type = %q", got)
	}
	if got := parsed.Header.Get("Message-Id"); !strings.HasSuffix(got, "@example.org>") {
		t.Errorf("message-id = %q", got)
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.ReplaceAll(body, "\n", "\r\n"); string(decoded) != want {
		t.Errorf("body = %q, want %q", decoded, want)
	}
}

// fakeSMTP is a minimal SMTP server for one session. It records the
// commands and the DATA payload.
type fakeSMTP struct {
	ln       net.Listener
	starttls bool
	cmds     chan []string
	data     chan string
}

func newFakeSMTP(t *testing.T, starttls bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, starttls: starttls, cmds: make(chan []string, 1), data: make(chan string, 1)}
	t.Cleanup(func() { _ = ln.Close() })
	go s.serve()
	return s
}

func (s *fakeSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeSMTP) serve() {
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	reply := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	var cmds []string
	defer func() { s.cmds <- cmds }()
	reply("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		cmds = append(cmds, verb)
		switch verb {
		case "EHLO":
			reply("250-fake")
			if s.starttls {
				reply("250-STARTTLS")
			}
			reply("250 AUTH PLAIN")
		case "AUTH", "MAIL", "RCPT", "RSET", "NOOP":
			if verb == "AUTH" {
				reply("235 ok")
			} else {
				reply("250 ok")
			}
		case "DATA":
			reply("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.data <- b.String()
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 unknown")
		}
	}
}

func TestSMTPMailerSend(t *testing.T) {
	srv := newFakeSMTP(t, false)
	m := NewSMTPMailer(config.SMTPConfig{
		Host: "127.0.0.1", Port: srv.port(), From: "JLU RAG <rag@example.org>",
		Username: "rag", Password: "secret", TLS: "none",
	})
	if err := m.Send(context.Background(), "jane@example.org", "Hallo", "Text\n.Punkt am Anfang"); err != nil {
		t.Fatal(err)
	}
	data := <-srv.data
	cmds := <-srv.cmds
	want := []string{"EHLO", "AUTH", "MAIL", "RCPT", "DATA", "QUIT"}
	if strings.Join(cmds, ",") != strings.Join(want, ",") {
		t.Errorf("commands = %v, want %v", cmds, want)
	}
	// A body line starting with "." arrives dot-stuffed.
	if !strings.Contains(data, "\r\n..Punkt am Anfang") {
		t.Errorf("data not dot-stuffed:\n%s", data)
	}
	if !strings.Contains(data, "To: <jane@example.org>\r\n") {
		t.Errorf("missing To header:\n%s", data)
	}
}

func TestSMTPMailerRequiresStartTLS(t *testing.T) {
	srv := newFakeSMTP(t, false)
	m := NewSMTPMailer(config.SMTPConfig{
		Host: "127.0.0.1", Port: srv.port(), From: "rag@example.org", TLS: "starttls",
	})
	err := m.Send(context.Background(), "jane@example.org", "Hallo", "Text")
	if !errors.Is(err, errNoStartTLS) {
		t.Fatalf("err = %v, want errNoStartTLS", err)
	}
	if cmds := <-srv.cmds; strings.Contains(strings.Join(cmds, ","), "MAIL") {
		t.Errorf("sent MAIL without TLS: %v", cmds)
	}
}

func TestSMTPMailerRejectsBadAddress(t *testing.T) {
	m := NewSMTPMailer(config.SMTPConfig{Host: "127.0.0.1", Port: 1, From: "rag@example.org", TLS: "none"})
	if err := m.Send(context.Background(), "jane@example.org\r\nRCPT TO:<x@y>", "s", "b"); err == nil {
		t.Fatal("want an error for an address with a line break")
	}
}
