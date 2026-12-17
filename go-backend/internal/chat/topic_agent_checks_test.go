package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/splitter"
	"github.com/justrag/go-backend/internal/tabular"
	"github.com/justrag/go-backend/internal/tabular/sqlexec"
)

// The checks after a question turn's answer judge it by everything it rests
// on: the first search, the later sources it cites, and what was computed.

const factcheckKey = "factcheck_in_chat"

var (
	numberNoteDE = "⚠ Nicht per Code berechnet: "
	firstContext = "[1] [Source: ordnung.pdf]\nFundstelle 1"
)

// askedOf returns the user messages the standard-path model got under the
// system prompt system.
func (tw *topicWiring) askedOf(t *testing.T, system string) []string {
	t.Helper()
	tw.mu.Lock()
	defer tw.mu.Unlock()
	var out []string
	for _, raw := range tw.requests {
		var req parityModelRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Fatal(err)
		}
		if len(req.Messages) == 2 && req.Messages[0].Content == system {
			out = append(out, req.Messages[1].Content)
		}
	}
	return out
}

// laterChunks is a kb_search whose two hits become sources 4 and 5.
func laterChunks() *mcp.Registry {
	return toolRegistry("kb_search", mcp.ToolResult{Chunks: []mcp.ResultChunk{
		{ID: "k1", FileID: "f7", FileName: "anhang.pdf", Content: "Der Satz ab 2024 beträgt 77,50 €."},
		{ID: "k2", FileID: "f8", FileName: "beiblatt.pdf", Content: "Das Beiblatt regelt die Anreise."},
	}}, nil)
}

func searchTurn() []ai.StreamChunk {
	return topicToolTurn("call-1", "kb_search", `{"query":"Satz"}`)
}

func TestAnswerEvidenceOnlyCitedLaterSources(t *testing.T) {
	later := []ChatSource{
		{Index: 4, FileName: "a.pdf", Content: "vier"},
		{Index: 5, FileName: "b.pdf", Content: "fünf"},
		{Index: 6, FileName: "c.pdf", Content: "sechs", NodeKind: "summary", TreeLevel: 2},
	}
	for _, c := range []struct {
		name, base, answer, table string
		outputs                   []string
		want                      string
	}{
		{"nothing later cited", "BASE", "Ja [1].", "", nil, "BASE"},
		{"cited, also with a page", "BASE", "Ja [1, 4], nein [6, S. 3].", "", nil,
			"BASE\n\n---\n\n[4] [Source: a.pdf]\nvier\n\n---\n\n[6] (summary, level 2) [Source: c.pdf]\nsechs"},
		{"all parts", "BASE", "Ja [5].", "## TABELLE\n- summe: 3\n", []string{"12\n", " ", "13"},
			"BASE\n\n---\n\n[5] [Source: b.pdf]\nfünf\n\n---\n\n## TABELLE\n- summe: 3\n\n---\n\n[computed]\n12\n\n---\n\n[computed]\n13"},
		{"no first result", "", "Ja [4].", "", nil, "[4] [Source: a.pdf]\nvier"},
	} {
		if got := answerEvidence(c.base, c.answer, later, c.table, c.outputs); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// The added part is capped, cited sources first, and a block is whole or
// missing. The first search's context is never cut.
func TestAnswerEvidenceCap(t *testing.T) {
	base := strings.Repeat("basis ", 30_000)
	big := strings.Repeat("wort ", 4_500)
	later := []ChatSource{{Index: 2, FileName: "a.pdf", Content: big}, {Index: 3, FileName: "b.pdf", Content: big}}
	got := answerEvidence(base, "[2] [3]", later, "", []string{"lang " + big, "kurz 42"})
	added, ok := strings.CutPrefix(got, base)
	if !ok {
		t.Fatal("the first search's context was changed")
	}
	if n := splitter.CountTokens(added); n > answerEvidenceMaxTokens || n < splitter.CountTokens(big)*2 {
		t.Errorf("%d tokens added, cap %d", n, answerEvidenceMaxTokens)
	}
	if strings.Count(added, strings.TrimSpace(big)) != 2 || strings.Contains(added, "lang ") || !strings.HasSuffix(added, "[computed]\nkurz 42") {
		t.Error("want both cited sources and the small output whole, and nothing of the large one")
	}
}

func TestQuestionTurnRunsFactcheckWithLaterSources(t *testing.T) {
	reg := laterChunks()
	calc := toolRegistry("calculator", mcp.ToolResult{Text: "155"}, nil)
	tool, _ := calc.Get("kb1", "calculator")
	reg.RegisterBuiltin(tool)
	tw, _, _ := questionWiring(t, topicWiringOpts{reg: reg, settings: map[string]*string{factcheckKey: strPtr("true")}},
		searchTurn(), topicToolTurn("call-2", "calculator", `{"expression":"2*77.5"}`), agentTextTurn("Zusammen 155,00 € [4]."))
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})

	asked := tw.askedOf(t, prompts.FactCheckSystemPrompt("de"))
	if len(asked) != 1 {
		t.Fatalf("%d fact checks, want 1:\n%s", len(asked), out)
	}
	for _, want := range []string{firstContext, "Fundstelle 3", "[4] [Source: anhang.pdf]\nDer Satz ab 2024 beträgt 77,50 €.", "[computed]\n155"} {
		if strings.Count(asked[0], want) != 1 {
			t.Errorf("want %q once in the fact check:\n%s", want, asked[0])
		}
	}
	if strings.Contains(asked[0], "beiblatt.pdf") {
		t.Errorf("the fact check has a source the answer does not cite:\n%s", asked[0])
	}
	if !strings.Contains(out, `"verification":{"verified":true`) {
		t.Errorf("no verdict in the stream:\n%s", out)
	}
}

// Each judge is switched on by its own key on a question turn.
func TestQuestionTurnRunsVerifiersUnderTheirSwitch(t *testing.T) {
	for _, c := range []struct{ key, system string }{
		{"chat_factuality_verifier_enabled", prompts.FactualityVerifierSystemPrompt("de")},
		{"chat_self_rag_enabled", prompts.SelfRAGSystemPrompt("de")},
	} {
		for _, on := range []string{"true", "false"} {
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterChunks(), settings: map[string]*string{
				"citation_validation_enabled": strPtr("false"), "chat_factuality_verifier_enabled": strPtr("true"),
				"chat_factuality_verifier_always_run": strPtr("true"), c.key: &on}}, searchTurn(), agentTextTurn("Neu [4]."))
			tw.send(t, sendMessageRequest{Message: simpleQuestion})
			asked := tw.askedOf(t, c.system)
			if (len(asked) == 1) != (on == "true") {
				t.Fatalf("%s=%s: %d calls", c.key, on, len(asked))
			}
			if on == "true" && !strings.Contains(asked[0], "[4] [Source: anhang.pdf]") {
				t.Errorf("%s: the later source is missing:\n%s", c.key, asked[0])
			}
		}
	}
}

// Also when the document is too large for the context and only the sandbox has
// it: the answer still rests on it.
func TestDocumentTurnStillSkipsFactcheck(t *testing.T) {
	for _, budget := range []int{100_000, 1} {
		files, chunks := smallTopic()
		tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, seeCitation: true,
			settings: map[string]*string{questionsKey: strPtr("true"), factcheckKey: strPtr("true"), "chat_factuality_verifier_enabled": strPtr("true"),
				"chat_factuality_verifier_always_run": strPtr("true"), "chat_self_rag_enabled": strPtr("true")}})
		tw.docs = testTurnDocs(budget, 200_000, doc("A1", topicWiringDoc, "Auszug", 6))
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
		if !strings.Contains(out, "Agent prüft die Dokumente") {
			t.Fatalf("budget %d: no document turn:\n%s", budget, out)
		}
		if tw.factcheck.Load() != 0 || len(tw.askedOf(t, prompts.SelfRAGSystemPrompt("de"))) != 0 || tw.followUps.Load() != 1 {
			t.Errorf("budget %d: want follow-up questions and no judge on a document turn", budget)
		}
	}
}

// A turn the agent could not start is checked like any normal answer.
func TestFallbackTurnIsCheckedAsNormal(t *testing.T) {
	run := func(value string) []string {
		tw, _, _ := questionWiring(t, topicWiringOpts{modelErr: errors.New("no model"),
			settings: map[string]*string{questionsKey: &value, factcheckKey: strPtr("true")}})
		tw.send(t, sendMessageRequest{Message: simpleQuestion})
		return tw.askedOf(t, prompts.FactCheckSystemPrompt("de"))
	}
	if got, want := run("true"), run("false"); len(want) != 1 || !slices.Equal(got, want) {
		t.Errorf("fact check of the fallback = %q\nwant %q", got, want)
	}
}

// earlierTurn is a conversation whose last answer is ai.
func earlierTurn(content string, sources string) *parityStore {
	return &parityStore{history: []MessageRow{
		{ID: "q1", ChatID: "chat1", Role: "user", Content: "Wie hoch war der Zuschuss?"},
		{ID: parityParent, ChatID: "chat1", Role: "ai", Content: content, Sources: json.RawMessage(sources)},
	}}
}

// Review focus 4: an amount from a source of an earlier answer is no computed
// figure. The earlier answer's own text proves nothing.
func TestAmountFromEarlierSourceNotFlagged(t *testing.T) {
	for _, c := range []struct {
		name  string
		store *parityStore
		want  bool
	}{
		{"in an earlier source", earlierTurn("Siehe Bescheid [1].", `[{"index":1,"fileName":"bescheid.pdf","fileId":"f9","content":"Zuschuss: 1.234,50 €"}]`), false},
		{"only in the earlier answer", earlierTurn("Es waren 1.234,50 €.", `[{"index":1,"fileName":"bescheid.pdf","fileId":"f9","content":"Zuschuss"}]`), true},
	} {
		tw, _, _ := questionWiring(t, topicWiringOpts{store: c.store}, agentTextTurn("Der Zuschuss betrug 1.234,50 €."))
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion, ParentMessageID: parityParent})
		if got := strings.Contains(out, numberNoteDE); got != c.want {
			t.Errorf("%s: flagged = %v, want %v:\n%s", c.name, got, c.want, out)
		}
	}
}

// amountRoleStore is a topic whose role prompt names an amount.
type amountRoleStore struct{ parityStore }

func (s *amountRoleStore) GetChatSystemPrompt(context.Context, string, string) (*string, error) {
	return strPtr("Du prüfst Reisen. Die Obergrenze ist 1.500 €."), nil
}

// What the user or the topic named needs no calculation: the question, the
// user's earlier messages, the role prompt and the Context line of a source.
// None of it supports another figure, and neither does an earlier answer.
func TestNamedAmountsAreEvidence(t *testing.T) {
	const named = "Ja, 1.500 € sind erlaubt [1]."
	asked := func(question, answer string) *parityStore {
		return &parityStore{history: []MessageRow{
			{ID: "q1", ChatID: "chat1", Role: "user", Content: question},
			{ID: parityParent, ChatID: "chat1", Role: "ai", Content: answer},
		}}
	}
	for _, c := range []struct {
		name, question string
		store          Store
		prefix         string
		historyOff     bool
		answer, note   string
	}{
		{name: "question", question: "Darf ich 1.500 € für eine Reise ausgeben?", answer: named},
		{name: "earlier question", store: asked("Ich habe 1.500 € beantragt.", "Gut."), answer: named},
		{name: "earlier question the model does not see", store: asked("Ich habe 1.500 € beantragt.", "Gut."), historyOff: true, answer: named},
		{name: "role prompt", store: &amountRoleStore{}, answer: named},
		{name: "context line", prefix: "Abschnitt zur Grenze von 1.500 €", answer: named},
		{name: "nowhere", answer: named, note: "1.500 €"},
		{name: "earlier answer", store: asked("Was gilt?", "Erlaubt sind 1.500 €."), answer: named, note: "1.500 €"},
		{name: "wrong sum", question: "Ich habe 100 € und 200 € ausgegeben, wie viel ist das?", answer: "100 € und 200 € sind 350 €.", note: "350 €"},
		// A bare number is no amount, as in every source.
		{name: "year", question: "Was galt 1500?", answer: named, note: "1.500 €"},
	} {
		t.Run(c.name, func(t *testing.T) {
			history := "true"
			if c.historyOff {
				history = "false"
			}
			tw, _, search := questionWiring(t, topicWiringOpts{store: c.store, settings: map[string]*string{"chat_answer_history_enabled": &history}}, agentTextTurn(c.answer))
			search.chunks[0].ContextualPrefix = c.prefix
			out := tw.send(t, sendMessageRequest{Message: cmp.Or(c.question, simpleQuestion), ParentMessageID: parityParent})
			want := ""
			if c.note != "" {
				want = numberNoteDE + c.note
			}
			got := ""
			for _, f := range topicSSEFrames(t, out) {
				if text, _ := f["content"].(string); strings.Contains(text, numberNoteDE) {
					got = strings.TrimSpace(text)
				}
			}
			if got != want {
				t.Errorf("note = %q, want %q", got, want)
			}
		})
	}
}

// A rewrite may name what the user named, too.
func TestRewriteMayNameTheUsersAmount(t *testing.T) {
	for question, kept := range map[string]bool{"Darf ich 1.500 € ausgeben?": false, simpleQuestion: true} {
		tw, _, _ := questionWiring(t, topicWiringOpts{replies: rewriteReplies("Ja, 1.500 € sind erlaubt [1]."), settings: rewriteSettings()}, agentTextTurn("Ja [1]."))
		out := tw.send(t, sendMessageRequest{Message: question})
		if got := strings.Contains(out, `"reason":"unchanged"`); got != kept || strings.Contains(out, `"refined_text":"Ja, 1.500 €`) == kept {
			t.Errorf("%s: rewrite dropped = %v, want %v:\n%s", question, got, kept, out)
		}
	}
}

func TestEarlierSourceTexts(t *testing.T) {
	capped := strings.Repeat("x", librarySourceSnippetRunes-8) + " 1.234,5" // of 1.234,56
	stored, _ := json.Marshal([]ChatSource{{FileName: "a.pdf", Content: "10,00 €"}, {FileName: "b.pdf", Content: capped}})
	got := earlierSourceTexts([]MessageRow{
		{Role: "user", Content: "1,00 €"},
		{Role: "ai", Content: "2,00 €", Sources: stored},
		{Role: "ai", Sources: json.RawMessage(`null`)},
		{Role: "ai"},
		// Findings of a research run: text a model wrote.
		{Role: "ai", Sources: json.RawMessage(`[{"content":"3,00 €","sources":[],"relevanceScore":1}]`)},
	})
	if len(got) != 2 || got[0] != "10,00 €" || strings.Contains(got[1], "1.234") {
		t.Errorf("texts = %q", got)
	}
}

func TestWrongSumStillFlagged(t *testing.T) {
	tw, _, search := questionWiring(t, topicWiringOpts{}, agentTextTurn("Zusammen 350,00 €: 100,00 € und 200,00 € [1]."))
	search.chunks[0].Content = "Teil A 100,00 €, Teil B 200,00 €"
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if !strings.Contains(storedAnswer(t, tw.h.store).Content, numberNoteDE+"350,00 €") || strings.Count(out, "200,00 €") != 1+strings.Count(firstSourceContents(t, out), "200,00 €") {
		t.Errorf("want only the wrong sum flagged:\n%s", out)
	}
}

func firstSourceContents(t *testing.T, out string) string {
	t.Helper()
	raw, _ := json.Marshal(firstSourcesFrame(t, out))
	return string(raw)
}

// The gate rewrites a question turn's answer from its evidence, but not one
// with a note: the rewrite could drop it.
func TestFlaggedAnswerIsNotRefined(t *testing.T) {
	refine := prompts.FactualityRefineSystemPrompt("de", prompts.RefineModeSurgical)
	for _, c := range []struct {
		name, answer string
		refined      bool
	}{{"no note", "Der Satz ist neu [4].", true}, {"note", "Der Satz ist 999,99 € [4].", false}} {
		tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterChunks(), replies: map[string]string{
			prompts.FactualityVerifierSystemPrompt("de"): `{"flagged_claims":[{"claim_text":"Der Satz","reason":"unsupported","cited_n":4}]}`,
			refine: "Überarbeitet [4].",
		}, settings: map[string]*string{"chat_factuality_verifier_enabled": strPtr("true"),
			"chat_factuality_verifier_always_run": strPtr("true"), "chat_factuality_gate_enabled": strPtr("true")}}, searchTurn(), agentTextTurn(c.answer))
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion})

		if len(tw.askedOf(t, prompts.FactualityVerifierSystemPrompt("de"))) == 0 {
			t.Fatalf("%s: the verifier did not run", c.name)
		}
		asked := tw.askedOf(t, refine)
		if (len(asked) > 0) != c.refined || strings.Contains(out, "refine_start") != c.refined || strings.Contains(out, "Überarbeitet") != c.refined {
			t.Errorf("%s: rewritten = %v, want %v:\n%s", c.name, len(asked) > 0, c.refined, out)
		}
		if strings.Contains(out, numberNoteDE) == c.refined {
			t.Errorf("%s: note in the wrong case:\n%s", c.name, out)
		}
		if c.refined && len(asked) == 1 && (!strings.Contains(asked[0], "[4] [Source: anhang.pdf]") || strings.Contains(asked[0], "beiblatt.pdf")) {
			t.Errorf("%s: want the cited later source and no other:\n%s", c.name, asked[0])
		}
	}
}

// An async turn's tasks run on the runner's context; the evidence and the
// veto on the rewrite reach them there, too.
func TestAsyncPostTasksGetEvidence(t *testing.T) {
	refine := prompts.FactualityRefineSystemPrompt("de", prompts.RefineModeSurgical)
	for _, noRefine := range []bool{true, false} {
		tw, _, _ := questionWiring(t, topicWiringOpts{replies: map[string]string{
			prompts.FactualityVerifierSystemPrompt("de"): `{"flagged_claims":[{"claim_text":"a","reason":"unsupported"}]}`, refine: "Neu."},
			settings: map[string]*string{factcheckKey: strPtr("true"), "chat_factuality_verifier_enabled": strPtr("true"),
				"chat_factuality_verifier_always_run": strPtr("true"), "chat_factuality_gate_enabled": strPtr("true")}})
		turn, cancel := context.WithCancel(context.Background())
		cancel() // the turn's own deadline is over
		deadline, stop := context.WithTimeout(context.Background(), time.Minute)
		defer stop()
		tw.h.runResponsePostTasks(withPostResponseContext(turn, deadline), chatResponseParams{kbID: "kb1", lang: "de", userMessage: "q",
			chatCtx: &ChatContext{Context: "nur die erste Suche"}, checks: &answerChecks{answer: "Antwort.", evidence: "alle Belege", noted: noRefine, amountNote: func(string) string { return "" }}}, "Antwort.", "a1", nil)
		asked := tw.askedOf(t, prompts.FactCheckSystemPrompt("de"))
		if len(asked) != 1 || !strings.Contains(asked[0], "alle Belege") || strings.Contains(asked[0], "nur die erste Suche") {
			t.Errorf("fact check = %q", asked)
		}
		if got := len(tw.askedOf(t, refine)); (got == 0) != noRefine {
			t.Errorf("noRefine %v: %d rewrites", noRefine, got)
		}
	}
}

// rewriteStore also records the texts a rewrite was stored with.
type rewriteStore struct {
	*parityStore
	mu       sync.Mutex
	rewrites []string
}

func (s *rewriteStore) UpdateMessageContent(_ context.Context, _, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rewrites = append(s.rewrites, content)
	return nil
}

// rewriteSettings switch the verifier and the refine gate on; rewriteReplies
// make the former flag a claim and the latter answer rewrite.
func rewriteSettings() map[string]*string {
	return map[string]*string{"chat_factuality_verifier_enabled": strPtr("true"),
		"chat_factuality_verifier_always_run": strPtr("true"), "chat_factuality_gate_enabled": strPtr("true")}
}

func rewriteReplies(rewrite string) map[string]string {
	return map[string]string{
		prompts.FactualityVerifierSystemPrompt("de"):                           `{"flagged_claims":[{"claim_text":"Der Satz","reason":"unsupported"}]}`,
		prompts.FactualityRefineSystemPrompt("de", prompts.RefineModeSurgical): rewrite,
	}
}

// A rewrite is held to the amount check, too: one with an amount nothing
// supports never reaches the reader or the store. Normal turns have no such
// check.
func TestRewriteWithInventedAmountIsDropped(t *testing.T) {
	const invented, supported = "Zusammen sind es 8.888,88 € [4].", "Der Satz beträgt 77,50 € [4], doppelt 155,00 €."
	for _, c := range []struct {
		name, agent, rewrite string
		kept                 bool // the streamed answer stays
	}{
		{"invented", "true", invented, true},
		{"supported", "true", supported, false},
		{"normal turn", "false", invented, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			settings := rewriteSettings()
			settings[questionsKey] = &c.agent
			reg := laterChunks()
			tool, _ := toolRegistry("calculator", mcp.ToolResult{Text: "155"}, nil).Get("kb1", "calculator")
			reg.RegisterBuiltin(tool)
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: reg, replies: rewriteReplies(c.rewrite), settings: settings},
				searchTurn(), topicToolTurn("call-2", "calculator", `{"expression":"2*77.5"}`), agentTextTurn("Der Satz ist neu [4]."))
			store := &rewriteStore{parityStore: &parityStore{}}
			tw.h.store = store
			checked := func() (n float64) {
				for _, o := range []string{"pass", "flagged", "cut_off", "no_amounts"} {
					n += testutil.ToFloat64(observability.TopicAgentNumberCheckTotalForTest().WithLabelValues(o))
				}
				return n
			}
			before := checked()
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})

			if len(tw.askedOf(t, prompts.FactualityRefineSystemPrompt("de", prompts.RefineModeSurgical))) != 1 {
				t.Fatalf("no rewrite was asked for:\n%s", out)
			}
			if c.kept && (strings.Contains(out, "8.888,88") || len(store.rewrites) != 0) {
				t.Errorf("the rewrite went out; stored %q:\n%s", store.rewrites, out)
			}
			if !c.kept && (!strings.Contains(out, `"refined_text":"`+c.rewrite) || !slices.Equal(store.rewrites, []string{c.rewrite})) {
				t.Errorf("the rewrite is missing; stored %q:\n%s", store.rewrites, out)
			}
			if got := strings.Contains(out, `"reason":"unchanged"`); got != c.kept || strings.Count(out, `"stage":"refine_complete"`) != 1 {
				t.Errorf("closing step says unchanged = %v, want %v:\n%s", got, c.kept, out)
			}
			if !strings.Contains(out, `"refine":{"mode":"surgical","claims_before":1,"claims_after":1}`) {
				t.Errorf("no refine status:\n%s", out)
			}
			want := 1.0
			if c.agent == "false" {
				want = 0
			}
			if got := checked() - before; got != want {
				t.Errorf("number checks counted = %v, want %v", got, want)
			}
		})
	}
}

// An async turn's refined text reaches its message through the closing step's
// refined_text: without it the message keeps the streamed answer.
func TestRewriteWithInventedAmountIsDroppedAsync(t *testing.T) {
	for _, note := range []string{"", "⚠ 8.888,88 €"} {
		tw, _, _ := questionWiring(t, topicWiringOpts{replies: rewriteReplies("Zusammen 8.888,88 €."), settings: rewriteSettings()})
		var frames []map[string]any
		var asked string
		_, _, refined := tw.h.runResponsePostTasks(withPostResponseContext(context.Background(), context.Background()), chatResponseParams{kbID: "kb1", lang: "de",
			chatCtx: &ChatContext{}, checks: &answerChecks{answer: "Antwort.", amountNote: func(s string) string { asked = s; return note }}},
			"Antwort.", "a1", func(f map[string]any) { frames = append(frames, f) })
		raw, _ := json.Marshal(frames)
		if asked != "Zusammen 8.888,88 €." || (refined == "") != (note != "") || strings.Contains(string(raw), "8.888,88") != (note == "") {
			t.Errorf("note %q: checked %q, refined %q, frames %s", note, asked, refined, raw)
		}
	}
}

// What reads the answer after it streamed gets it without the ⚠ note, which is
// ours and no claim of the answer. The reader and the store get both. With a
// document the note stays in.
func TestPostTasksReadAnswerWithoutNote(t *testing.T) {
	for _, document := range []bool{false, true} {
		settings := map[string]*string{factcheckKey: strPtr("true"), "chat_factuality_verifier_enabled": strPtr("true"),
			"chat_factuality_verifier_always_run": strPtr("true"), "chat_longmem_enabled": strPtr("true"),
			"ragas_sampling_enabled": strPtr("true"), "ragas_sampling_rate": strPtr("1")}
		o := topicWiringOpts{settings: settings}
		turn := agentTextTurn("Es sind 999,99 € [1].")
		tw, _, _ := questionWiring(t, o, turn)
		if document {
			files, chunks := smallTopic()
			tw = newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, seeCitation: true, settings: settings,
				agent: &agentFakeClient{turns: [][]ai.StreamChunk{turn}}})
		}
		queue := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
		client, inspector := asynq.NewClient(queue), asynq.NewInspector(queue)
		defer func() { _, _ = client.Close(), inspector.Close() }()
		tw.h.asynqClient, tw.h.longmemStore = client, &spyLongmem{}
		out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
		if !strings.Contains(out, numberNoteDE) || !strings.Contains(storedAnswer(t, tw.h.store).Content, numberNoteDE) {
			t.Fatalf("document %v: no note:\n%s", document, out)
		}
		readers := []string{prompts.FollowUpQuestionsSystem("de"), prompts.ExtractSalientFactsSystemPrompt("de")}
		samples, _ := inspector.ListPendingTasks(jobs.QueueBatch)
		if (len(samples) == 1) == document {
			t.Errorf("document %v: %d RAGAS samples", document, len(samples))
		}
		for _, s := range samples {
			if raw := string(s.Payload); !strings.Contains(raw, "999,99 €") || strings.Contains(raw, "Nicht per Code berechnet") {
				t.Errorf("RAGAS sample = %s", raw)
			}
		}
		if !document {
			readers = append(readers, prompts.FactCheckSystemPrompt("de"), prompts.FactualityVerifierSystemPrompt("de"))
		}
		for _, system := range readers {
			asked := tw.askedOf(t, system)
			if len(asked) != 1 || !strings.Contains(asked[0], "999,99 €") || strings.Contains(asked[0], "Nicht per Code berechnet") != document {
				t.Errorf("document %v: %.40q reads %q", document, system, asked)
			}
		}
	}
}

// Review focus 5: the citation check finds a source of the second search
// under the number the answer uses.
func TestCitationCheckSeesSecondSearch(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterChunks(), settings: map[string]*string{
		"citation_validation_enabled": strPtr("true"), "citation_validation_semantic_threshold": strPtr("0")}},
		searchTurn(), agentTextTurn("Das Beiblatt regelt die Anreise [5]. Mehr dazu fehlt [6]."))
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if !strings.Contains(out, `{"n":5,"verified":true,"method":"ngram"}`) || !strings.Contains(out, `{"n":6,"verified":false,"reason":"out_of_range"}`) {
		t.Errorf("citation verdicts:\n%s", out)
	}
}

// The verdicts of a question turn show a reader without seeCitations no more
// than those of a normal one.
func TestQuestionTurnChecksHideSources(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterChunks(), settings: map[string]*string{
		factcheckKey: strPtr("true"), "citation_validation_enabled": strPtr("true")},
		replies: map[string]string{prompts.FactCheckSystemPrompt("de"): `{"verified":false,"score":40,"issues":["Unbelegt [4]"]}`}},
		searchTurn(), agentTextTurn("Das Beiblatt regelt die Anreise [5]."))
	tw.seeCitations = false
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if !strings.Contains(out, `"issues":["Unbelegt"]`) {
		t.Fatalf("no verdict:\n%s", out)
	}
	for _, s := range []string{"anhang.pdf", "beiblatt.pdf", "77,50", `"n":5`, "[4]", "[5]"} {
		if strings.Contains(out, s) {
			t.Errorf("%q reaches the reader:\n%s", s, out)
		}
	}
}

// Figures the spreadsheet query returned are evidence for the amount check
// and for the judges; a number that only its SQL names is not for the former.
func TestSpreadsheetResultIsEvidence(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{settings: map[string]*string{factcheckKey: strPtr("true"), "chat_tabular_query_enabled": strPtr("true")}},
		agentTextTurn("Es sind 41.267,42 €, die Grenze ist 777,77 €."))
	gen := &fakeGen{steps: []genStep{{prop: sqlProp(`SELECT summe FROM tabular.gebaeude WHERE summe > 777.77 LIMIT 5`)}}}
	ex := &fakeExec{results: []execStep{{res: &sqlexec.Result{
		Columns: []string{"summe"}, Rows: []map[string]any{{"summe": 41267.420000000006}}, RowCount: 1}}}}
	tw.h.tabularRouter = newTestRouter(&fakeCat{has: true, entries: []tabular.CatalogEntry{testTabularEntry()}}, ex, gen.fn, testTabularCfg(), nil)
	out := tw.send(t, sendMessageRequest{Message: tabTestQuery})

	if got := storedAnswer(t, tw.h.store).Content; !strings.HasSuffix(got, numberNoteDE+"777,77 €") {
		t.Errorf("want only the figure from the SQL flagged: %q", got)
	}
	asked := tw.askedOf(t, prompts.FactCheckSystemPrompt("de"))
	if len(asked) != 1 || strings.Count(asked[0], "## TABELLENABFRAGE") != 1 || !strings.Contains(asked[0], "- summe: 41267.420000000006") {
		t.Errorf("the judges lack the spreadsheet result: %q\n%s", asked, out)
	}
}

// Only numeric cells are computed figures: a year in a date or an account
// number in a text supports no amount, an amount written in a text does.
func TestSpreadsheetCellTypes(t *testing.T) {
	for _, c := range []struct {
		cell   any
		amount string
		ok     bool
		typed  int // 0: column types unknown, 1: no NUMERIC column, 2: a is NUMERIC
	}{
		{"4711", "4.711,00 €", false, 1}, // a TEXT cell of digits
		{"4711.50", "4.711,50 €", true, 2},
		{"4711", "4.711,00 €", true, 0}, // types unknown: the shape decides
		{int64(1500), "1.500,00 €", true, 0},
		{float64(12.5), "12,50 €", true, 0},
		{"-1234.5", "1.234,50 €", true, 0},
		{"2024-01-31", "2.024,00 €", false, 0},
		{"2024-01-31T00:00:00Z", "2.024,00 €", false, 0},
		{"Konto 4711", "4.711,00 €", false, 0},
		{"Miete 4.711,00 €", "4.711,00 €", true, 0},
		{true, "1,00 €", false, 0},
		{nil, "0,00 €", false, 0},
	} {
		tw, _, _ := questionWiring(t, topicWiringOpts{settings: map[string]*string{"chat_tabular_query_enabled": strPtr("true")}}, agentTextTurn("Es sind "+c.amount+"."))
		gen := &fakeGen{steps: []genStep{{prop: sqlProp(`SELECT a, b FROM tabular.gebaeude LIMIT 5`)}}}
		ex := &fakeExec{results: []execStep{{res: &sqlexec.Result{
			Columns: []string{"a", "b"}, Rows: []map[string]any{{"a": c.cell, "b": "x"}}, RowCount: 1}}}}
		switch c.typed {
		case 1:
			ex.results[0].res.Numeric = map[string]bool{}
		case 2:
			ex.results[0].res.Numeric = map[string]bool{"a": true}
		}
		tw.h.tabularRouter = newTestRouter(&fakeCat{has: true, entries: []tabular.CatalogEntry{testTabularEntry()}}, ex, gen.fn, testTabularCfg(), nil)
		out := tw.send(t, sendMessageRequest{Message: tabTestQuery})
		if len(ex.calls) != 1 {
			t.Fatal("the query did not run")
		}
		if got := !strings.Contains(out, numberNoteDE); got != c.ok {
			t.Errorf("cell %v supports %s = %v, want %v", c.cell, c.amount, got, c.ok)
		}
	}
}

// Tools of one response run at the same time: hits they share become one
// source, and the numbers have no gap.
func TestRepeatedHitsFromConcurrentCalls(t *testing.T) {
	const calls = 40
	r := &topicAgentRun{questions: true, sourceBase: 1, firstSources: []ChatSource{{Index: 1, ChunkID: "c0", Content: "Text 0"}}}
	got := make([]map[string]int, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			var hits []mcp.ResultChunk
			for j := range 4 {
				n := strconv.Itoa((i + j) % 4)
				hits = append(hits, mcp.ResultChunk{ID: "c" + n, Content: "Text " + n})
			}
			got[i] = map[string]int{}
			for _, s := range r.numberChunks(hits) {
				got[i][s["id"].(string)] = s["source"].(int)
			}
		})
	}
	wg.Wait()
	for i := range got {
		if !maps.Equal(got[i], got[0]) || got[i]["c0"] != 1 {
			t.Errorf("call %d numbers %v, call 0 %v", i, got[i], got[0])
		}
	}
	sources := r.result().Sources
	if len(sources) != 3 {
		t.Fatalf("%d sources, want 3", len(sources))
	}
	for i, s := range sources {
		if s.Index != i+2 || got[0][s.ChunkID] != s.Index {
			t.Errorf("source %d = %+v", i, s)
		}
	}
}

// A matches prompt that ends with its list leaves nothing to put the note
// after; it must not land at the start of the prompt.
func TestMatchesNoteNeedsRequirements(t *testing.T) {
	note := prompts.TopicAgentMatchesNote("de")
	if got := addMatchesNote("Regeln. Liste.", "", "de"); got != "Regeln. Liste." {
		t.Errorf("without requirements: %q", got)
	}
	if got := addMatchesNote("Regeln. Liste. Alle nennen. Ende", " Alle nennen.", "de"); got != "Regeln. Liste. Alle nennen."+note+" Ende" {
		t.Errorf("with requirements: %q", got)
	}
}

// Ruling I: a hit that is already a source of the turn keeps its number when
// that source holds its text; else it becomes a source of its own.
func TestRepeatedHitKeepsItsNumber(t *testing.T) {
	first := []ChatSource{{Index: 1, ChunkID: "c1", FileID: "f1", Content: "Absatz  eins.\nAbsatz zwei."}, {Index: 2, FileID: "f2", FileName: "b.pdf", Content: "ohne Kennung"}}
	hits := []mcp.ResultChunk{
		{ID: "c1", FileID: "f1", Content: "eins. Absatz zwei."},             // part of source 1
		{ID: "c1", FileID: "f1", Content: "Absatz zwei. Absatz drei."},      // more than source 1 → 3
		{ID: "c1", FileID: "f1", Content: "Absatz drei."},                   // part of 3
		{ID: "c9", FileID: "f1", Content: "Absatz zwei."},                   // another chunk → 4
		{ID: "c9", FileID: "f1", Content: "Absatz zwei. Und mehr."},         // → 5
		{ID: "", FileID: "f2", FileName: "b.pdf", Content: "ohne  Kennung"}, // source 2
	}
	for _, c := range []struct {
		questions bool
		want      []int
		added     int
	}{{true, []int{1, 3, 3, 4, 5, 2}, 3}, {false, []int{3, 3, 3, 4, 4, 5}, 3}} {
		r := &topicAgentRun{questions: c.questions, sourceBase: 2}
		if c.questions {
			r.firstSources = first
		}
		shown, all := r.addSources(hits)
		var got []int
		for _, s := range shown {
			got = append(got, s["source"].(int))
		}
		if !slices.Equal(got, c.want) || len(all) != c.added {
			t.Errorf("questions %v: numbers %v with %d added, want %v and %d", c.questions, got, len(all), c.want, c.added)
		}
		for i, s := range all {
			if s.Index != 3+i {
				t.Errorf("questions %v: source %d has number %d", c.questions, 3+i, s.Index)
			}
		}
	}
}

func TestRepeatedHitIsNoNewSource(t *testing.T) {
	reg := toolRegistry("kb_search", mcp.ToolResult{Chunks: []mcp.ResultChunk{{ID: "c1", FileID: "f1", FileName: "ordnung.pdf", Content: "Fundstelle 1"}}}, nil)
	tw, fc, _ := questionWiring(t, topicWiringOpts{reg: reg}, searchTurn(), agentTextTurn("Ja [1]."))
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if reqs := fc.requests(); len(reqs) != 2 || !strings.Contains(requestJSON(reqs[1]), `\"source\":1}`) {
		t.Errorf("the model does not see number 1: %v", reqs)
	}
	if got := storedAnswer(t, tw.h.store).Sources; len(got) != 3 || strings.Count(out, `"sources":`) != 1 {
		t.Errorf("%d stored sources, want the first three:\n%s", len(got), out)
	}
}

// Ruling G: the last step of a question turn may quote figures of a source.
func TestQuestionTurnFinalBlock(t *testing.T) {
	const block = `This is your last step: no more tools are available. Do not call a tool and do not announce further steps.
- Answer the user's question now, from the sources and results already obtained in this conversation, and cite the sources.
- Figures that a source states may be quoted as they are. State a computed figure only if a tool computed it. Never compute or estimate one yourself.
- Say plainly what you could not find or check.`
	for _, questions := range []bool{true, false} {
		// The step limit, then an empty answer and its retry.
		steps, _ := (&topicAgentRun{questions: questions}).limits()
		turns := make([][]ai.StreamChunk, 0, steps+2)
		for range steps {
			turns = append(turns, topicToolTurn("c", "kb_search", `{"query":"x"}`))
		}
		fc := &agentFakeClient{turns: append(turns, emptyTurn(), agentTextTurn("Ok."))}
		p := topicAgentTestParams(false)
		p.Questions = questions
		var rec topicRecorder
		if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil {
			t.Fatal(err)
		}
		want, other := prompts.TopicAgentFinalBlock, block
		if questions {
			want, other = other, want
		}
		reqs := fc.requests()
		if len(reqs) != steps+2 {
			t.Fatalf("%d model calls", len(reqs))
		}
		for i, r := range reqs {
			last := 0
			if i >= steps {
				last = 1
			}
			if sys := r.Messages[0].Content; strings.Count(sys, want) != last || strings.Contains(sys, other) {
				t.Errorf("questions %v, call %d: wrong final block:\n%s", questions, i+1, sys)
			}
		}
	}
}
