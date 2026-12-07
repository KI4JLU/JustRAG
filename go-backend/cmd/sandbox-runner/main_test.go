package main

import (
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/sandbox/runner"
)

func TestReadTokens(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	for name, tc := range map[string]struct {
		env             map[string]string
		token, wantHash string
		wantErr         bool
	}{
		"trimmed token": {env: map[string]string{"SANDBOX_TOKEN": " secret\n"}, token: "secret"},
		"trimmed hash":  {env: map[string]string{"SANDBOX_TOKEN_SHA256": hash + "\r\n"}, wantHash: hash},
		"blank token":   {env: map[string]string{"SANDBOX_TOKEN": " \n"}, wantErr: true},
		"blank hash":    {env: map[string]string{"SANDBOX_TOKEN_SHA256": "\n"}, wantErr: true},
		"empty hash":    {env: map[string]string{"SANDBOX_TOKEN_SHA256": ""}, wantErr: true},
		"bad hash":      {env: map[string]string{"SANDBOX_TOKEN_SHA256": "ab"}, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var cfg runner.Config
			err := readTokens(&cfg)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error: %v", err, tc.wantErr)
			}
			if err == nil && (cfg.Token != tc.token || cfg.TokenSHA256 != tc.wantHash) {
				t.Errorf("got token %q, hash %q", cfg.Token, cfg.TokenSHA256)
			}
		})
	}
}
