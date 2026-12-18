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

// runGate runs the refine gate with a model that replies reply.
func runGate(t *testing.T, original, reply string, claims []ai.FlaggedClaim, forceHolistic bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { parityReply(w, reply) }))
	defer srv.Close()
	h := &Handler{aiResolver: ai.NewConfigResolver(topicWiringConfig{baseURL: srv.URL})}
	turn := withPostResponseContext(context.Background(), context.Background())
	refined, _, _ := h.runRefineGate(turn, nil, "Frage", original, "Kontext", "kb1", "de", "m1", claims, claims, forceHolistic)
	return refined
}

// A correction may rewrite the whole sentence its claim stands in: a short
// answer of one sentence can be corrected, a rewrite that also drops the
// sentence after it cannot.
func TestSurgicalRefineMayRewriteTheFlaggedSentence(t *testing.T) {
	first := "Laut der Prüfungsordnung ist der Antrag auf Verlängerung der Abgabefrist schriftlich beim Prüfungsausschuss des jeweiligen Fachbereichs bis spätestens zwei Wochen vor dem regulären Abgabetermin einzureichen [1]."
	claims := []ai.FlaggedClaim{{ClaimText: "bis spätestens zwei Wochen vor dem", Reason: "contradicted"}}
	const fix = "Der Antrag ist formlos einzureichen [1]."
	if got := runGate(t, first, fix, claims, false); got != fix {
		t.Errorf("a correction of the only sentence was refused: %q", got)
	}
	second := " Über den Antrag entscheidet der Vorsitz des Prüfungsausschusses nach Anhörung der betreuenden Lehrperson innerhalb von zehn Arbeitstagen [2]."
	if got := runGate(t, first+second, fix, claims, false); got != "" {
		t.Errorf("a rewrite that drops an unflagged sentence was kept: %q", got)
	}
}

// A holistic rewrite (four claims or more) that collapses to a refusal is
// dropped, unless the answer as a whole was judged useless.
func TestHolisticRefineCollapseIsDropped(t *testing.T) {
	original := strings.Repeat("Der Antrag ist bis zum 15.03. beim Prüfungsamt einzureichen [1]. ", 8)
	claims := []ai.FlaggedClaim{
		{ClaimText: "15.03.", Reason: "unsupported"}, {ClaimText: "Prüfungsamt", Reason: "unsupported"},
		{ClaimText: "einzureichen", Reason: "unsupported"}, {ClaimText: "Antrag", Reason: "unsupported"},
	}
	const refusal = "Die Quellen geben dazu keine Auskunft."
	if got := runGate(t, original, refusal, claims, false); got != "" {
		t.Errorf("a collapsed holistic rewrite was kept: %q", got)
	}
	if got := runGate(t, original, refusal, claims, true); got != refusal {
		t.Errorf("a rewrite of a useless answer was refused: %q", got)
	}
}
