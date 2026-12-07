package app

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/config"
)

func TestNewCodeExecutor(t *testing.T) {
	const url, token = "http://sandbox.example", "very-secret-token"
	for _, tc := range []struct {
		name, url, token string
		want, warns      bool
	}{
		{name: "both", url: url, token: token, want: true},
		{name: "none"},
		{name: "only the URL", url: url, warns: true},
		{name: "only the token", token: token, warns: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(old)

			got := newCodeExecutor(&config.Config{SandboxURL: tc.url, SandboxToken: tc.token}, nil, nil, nil)
			if (got != nil) != tc.want {
				t.Errorf("executor = %v", got)
			}
			if warned := strings.Contains(logs.String(), "level=WARN"); warned != tc.warns {
				t.Errorf("warned = %v: %s", warned, logs.String())
			}
			if strings.Contains(logs.String(), token) {
				t.Error("the token was logged")
			}
		})
	}
}
