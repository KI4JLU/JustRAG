package mailer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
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
	ln         net.Listener
	starttls   bool
	rejectRcpt bool // answer RCPT with 550 and an echo of the command
	cmds       chan []string
	data       chan string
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
			if verb == "RCPT" && s.rejectRcpt {
				reply("550 rejected " + line)
				continue
			}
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

func TestSMTPSend(t *testing.T) {
	srv := newFakeSMTP(t, false)
	m := NewSMTP(config.SMTPConfig{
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

func TestSMTPRequiresStartTLS(t *testing.T) {
	srv := newFakeSMTP(t, false)
	m := NewSMTP(config.SMTPConfig{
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

func TestSMTPRejectsBadAddress(t *testing.T) {
	m := NewSMTP(config.SMTPConfig{Host: "127.0.0.1", Port: 1, From: "rag@example.org", TLS: "none"})
	if err := m.Send(context.Background(), "jane@example.org\r\nRCPT TO:<x@y>", "s", "b"); err == nil {
		t.Fatal("want an error for an address with a line break")
	}
}

// Oracle: Diagnose's contract — the stage and the numeric reply code of a
// failed Send, never the reply text a relay may fill with the message.
func TestDiagnose(t *testing.T) {
	echo := &textproto.Error{Code: 550, Msg: "rejected https://rag.example/setup-password#token=secret"}
	cases := []struct {
		name      string
		err       error
		wantStage string
		wantCode  int
	}{
		{"server reply", stageError("rcpt to", echo), "rcpt to", 550},
		{"wrapped again", fmt.Errorf("outer: %w", stageError("data", echo)), "data", 550},
		{"no reply", stageError("dial", errors.New("connection refused")), "dial", 0},
		{"not a send error", errors.New("other"), "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stage, code := Diagnose(tc.err)
			if stage != tc.wantStage || code != tc.wantCode {
				t.Errorf("Diagnose = %q, %d; want %q, %d", stage, code, tc.wantStage, tc.wantCode)
			}
		})
	}
}

// Oracle: Error's contract — its text names the stage and the reply code
// and never the reply text, while the cause stays reachable.
func TestErrorTextIsSafe(t *testing.T) {
	echo := &textproto.Error{Code: 550, Msg: "rejected https://rag.example/setup-password#token=secret"}
	err := fmt.Errorf("deliver: %w", stageError("rcpt to", echo))
	if got := err.Error(); got != "deliver: smtp rcpt to: reply 550" {
		t.Errorf("text = %q", got)
	}
	var te *textproto.Error
	if !errors.As(err, &te) || te != echo {
		t.Error("the cause must stay reachable through Unwrap")
	}
	if got := stageError("dial", errors.New("dial tcp 10.0.0.1:25: refused")).Error(); got != "smtp dial failed" {
		t.Errorf("text without a reply = %q", got)
	}
}

// Oracle: a server refusal arrives as a stage error carrying the reply code.
func TestSMTPSendRefusalHasStageAndCode(t *testing.T) {
	srv := newFakeSMTP(t, false)
	srv.rejectRcpt = true
	m := NewSMTP(config.SMTPConfig{Host: "127.0.0.1", Port: srv.port(), From: "rag@example.org", TLS: "none"})
	err := m.Send(context.Background(), "jane@example.org", "s", "b")
	if stage, code := Diagnose(err); stage != "rcpt to" || code != 550 {
		t.Fatalf("Diagnose(%v) = %q, %d; want rcpt to, 550", err, stage, code)
	}
}
