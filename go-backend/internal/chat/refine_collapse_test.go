package chat

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
)

// A surgical rewrite corrects the flagged claims and keeps the rest: one that
// drops most of the text nobody flagged (the model answered with the example
// "the sources don't say" for the whole answer) is refused, the answer stays.
func TestSurgicalRefineKeepsUnflaggedText(t *testing.T) {
	const original = "Der Antrag ist bis zum 15.03. einzureichen [1]. Zuständig ist das Prüfungsamt im Gebäude B [2]. " +
		"Die Frist gilt für alle Studiengänge [1]. Unterlagen werden per Post nachgereicht [3]."
	claims := []ai.FlaggedClaim{{ClaimText: "Unterlagen werden per Post nachgereicht [3].", Reason: "unsupported"}}
	cases := []struct {
		name, reply string
		kept        bool
	}{
		{"whole answer replaced", "Die Quellen geben dazu keine Auskunft.", false},
		{"flagged sentence replaced", strings.Replace(original, "Unterlagen werden per Post nachgereicht [3].", "Die Quellen geben dazu keine Auskunft.", 1), true},
		{"flagged sentence dropped", strings.Replace(original, " Unterlagen werden per Post nachgereicht [3].", "", 1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { parityReply(w, tc.reply) }))
			defer srv.Close()
			var logs bytes.Buffer
			logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { logctx.SetBase(nil) })

			h := &Handler{aiResolver: ai.NewConfigResolver(topicWiringConfig{baseURL: srv.URL})}
			turn := withPostResponseContext(context.Background(), context.Background()) // no store to persist to
			refined, status, _ := h.runRefineGate(turn, nil, "Frage", original, "Kontext", "kb1", "de", "m1", claims, claims, false)
			if got := refined != ""; got != tc.kept {
				t.Fatalf("rewrite kept = %v, want %v (refined %q)", got, tc.kept, refined)
			}
			if !tc.kept {
				if status == nil || status.ClaimsAfter != len(claims) || !strings.Contains(logs.String(), "dropped unflagged text") {
					t.Errorf("status %+v, log: %s", status, logs.String())
				}
			}
		})
	}
}
