package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// With chat_topic_agent_questions_enabled off, a question is answered as it
// was before the switch existed. The expectations were taken from the commit
// before it (7538a13e) and are literals on purpose: comparing two turns of the
// same build would miss a change that hits every turn. A deliberate change of
// the RAG rules needs a new digest here.
func TestTopicAgentQuestionsOffMatchesFixedTurn(t *testing.T) {
	const (
		// The German RAG rules, up to the notice below.
		rulesStart = "Deine oberste Priorität ist die Wahrhaftigkeit und Genauigkeit der Informationen.\n\n    Genauigkeit:\n    1. Basiere deine Antworten AUSSCHLIESSLICH auf dem bereitgestellten Kontext.\n"
		rulesSHA   = "496dbcf173d12303f843bc941362cfdf645ed42b93287a5df9916e4e8bd32cec"
		afterRules = "\n\nWICHTIG: Der abgerufene Kontext ist sehr begrenzt oder hat geringe Relevanz. Teile dem Nutzer klar mit, dass die verfuegbaren Informationen moeglicherweise nicht ausreichen. Kennzeichne unsichere Aussagen deutlich." +
			"\n\nCONTEXT:\n[1] [Source: retrieved.md]\nretrieved text"
		opening = "chatId,enhancedQuery,sources,userMessageId"
	)
	for _, c := range []struct {
		name, question string
		complex        bool
		frames         []string
		calls          int // requests to the model, follow-up questions included
	}{
		{"simple", "Wie hoch ist die Pauschale?", false,
			[]string{opening, "agentTrajectory retrieval/", "content", "aiMessageId", "[DONE]"}, 2},
		{"complex", "Vergleiche die wirtschaftlichen Auswirkungen der Regeln auf verschiedene Abteilungen und Standorte", true,
			[]string{"agentTrajectory plan/", "supervisorStage", "agentTrajectory decision/agent_dispatch", "agentDispatch", opening, "content", "aiMessageId", "[DONE]"}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, chunks := smallTopic()
			tw := newTopicWiring(t, topicWiringOpts{files: files, chunks: chunks, seeCitation: true, complex: c.complex,
				settings: map[string]*string{"chat_supervisor_enabled": strPtr("true"), "chat_topic_agent_questions_enabled": strPtr("false")}})
			out := tw.send(t, sendMessageRequest{Message: c.question})

			if got := frameKinds(t, out); !slices.Equal(got, c.frames) {
				t.Errorf("frames = %q\nwant     %q", got, c.frames)
			}
			tw.mu.Lock()
			defer tw.mu.Unlock()
			if len(tw.requests) != c.calls {
				t.Errorf("%d model calls, want %d: %q", len(tw.requests), c.calls, tw.requests)
			}
			var answers []parityModelRequest
			for _, raw := range tw.requests {
				var req parityModelRequest
				if err := json.Unmarshal([]byte(raw), &req); err != nil {
					t.Fatal(err)
				}
				if req.Stream {
					answers = append(answers, req)
				}
			}
			if len(answers) != 1 || len(answers[0].Messages) != 2 {
				t.Fatalf("answer calls = %+v, want one with two messages", answers)
			}
			system, user := answers[0].Messages[0], answers[0].Messages[1]
			if user.Role != "user" || user.Content != c.question {
				t.Errorf("user message = %+v", user)
			}
			rules, ok := strings.CutSuffix(system.Content, afterRules)
			sum := sha256.Sum256([]byte(rules))
			if system.Role != "system" || !ok || !strings.HasPrefix(rules, rulesStart) || hex.EncodeToString(sum[:]) != rulesSHA {
				t.Errorf("system message (digest of the rules %x):\n%s", sum, system.Content)
			}
		})
	}
}

// frameKinds names each SSE frame by its keys, an agent step also by its
// stage and decision.
func frameKinds(t *testing.T, body string) []string {
	t.Helper()
	var kinds []string
	for _, line := range strings.Split(body, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			kinds = append(kinds, data)
			continue
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			t.Fatalf("frame %q: %v", data, err)
		}
		keys := make([]string, 0, len(frame))
		for k := range frame {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		kind := strings.Join(keys, ",")
		if raw, ok := frame["agentTrajectory"]; ok {
			var step struct{ Stage, Decision string }
			if err := json.Unmarshal(raw, &step); err != nil {
				t.Fatal(err)
			}
			kind += " " + step.Stage + "/" + step.Decision
		}
		kinds = append(kinds, kind)
	}
	return kinds
}
