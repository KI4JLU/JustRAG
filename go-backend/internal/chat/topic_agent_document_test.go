package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/userfiles"
)

// The document rule: with chat_topic_agent_enabled on, the agent answers only
// when the conversation has an attached document; every other turn is the
// standard path's, as with the flag off. These tests load the documents the
// way production does (message attachments, then their text).

const (
	reformatQuestion = "kannst du das als Tabelle erstellen?"
	complexQuestion  = "Vergleiche die wirtschaftlichen Auswirkungen der Regeln auf verschiedene Abteilungen und Standorte"
)

// conversationFiles is the attachment store and text source of a conversation
// whose message msgID carries one document.
type conversationFiles struct {
	AttachmentStore
	msgID   string
	textErr error
	listErr error
	reads   atomic.Int32 // MessageAttachments calls
	texts   atomic.Int32
}

func (c *conversationFiles) MessageAttachments(_ context.Context, ids []string) ([]attachedFile, error) {
	c.reads.Add(1)
	if c.listErr != nil {
		return nil, c.listErr
	}
	if c.msgID == "" || !slices.Contains(ids, c.msgID) {
		return nil, nil
	}
	return []attachedFile{{MessageID: c.msgID, File: &userfiles.UserFile{ID: "uf1", OwnerUserID: "user1", Name: "beleg.pdf"}}}, nil
}

func (c *conversationFiles) Text(context.Context, *userfiles.UserFile) (*parser.ParseResult, error) {
	c.texts.Add(1)
	if c.textErr != nil {
		return nil, c.textErr
	}
	return &parser.ParseResult{Text: "Beleg 12,00"}, nil
}

// conversation is a question, its answer, and the files of the turn.
func conversation() []MessageRow {
	return []MessageRow{
		{ID: "q1", ChatID: "chat1", Role: "user", Content: "Was gilt?"},
		{ID: parityParent, ChatID: "chat1", Role: "ai", Content: "Vorherige Antwort."},
	}
}

func documentWiring(t *testing.T, o topicWiringOpts, files *conversationFiles) (*topicWiring, *agentFakeClient) {
	t.Helper()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Agent answer.")}}
	o.files, o.chunks = smallTopic()
	o.agent, o.seeCitation, o.noDocument = fc, true, true
	if o.store == nil {
		o.store = &parityStore{history: conversation()}
	}
	tw := newTopicWiring(t, o)
	tw.h.attachmentFiles, tw.h.libraryText = files, files
	return tw, fc
}

// Flag on without a document = flag off: the same frames, the same model
// requests, the same stored messages, the same searches.
func TestTopicAgentWithoutDocumentIsFlagOff(t *testing.T) {
	early := map[string]*string{"chat_sse_early_open_enabled": strPtr("true")}
	cases := []struct {
		name     string
		message  string
		settings map[string]*string
		files    conversationFiles
		selected []string
		marker   string
		// reads are the attachment lookups with the flag on and off.
		readsOn, readsOff int32
	}{
		{name: "question", message: "Was gilt für Belege und Quittungen?", marker: "Standard answer", readsOn: 1, readsOff: 1},
		{name: "early open", message: "Was gilt für Belege und Quittungen?", settings: early, marker: ": open", readsOn: 1, readsOff: 1},
		{name: "complex question", message: complexQuestion, marker: "Standard answer", readsOn: 1, readsOff: 1},
		{name: "all files selected", message: "Was gilt?", selected: []string{"f1"}, marker: "Standard answer", readsOn: 1, readsOff: 1},
		// The reformat route reads no attachments; the rule has to.
		{name: "reformat", message: reformatQuestion, marker: `"transform_followup"`, readsOn: 1, readsOff: 0},
		{name: "unreadable document", message: "Was gilt?", files: conversationFiles{msgID: "q1", textErr: errors.New("gone")}, marker: "Standard answer", readsOn: 1, readsOff: 1},
		{name: "reformat, unreadable document", message: reformatQuestion, files: conversationFiles{msgID: "q1", textErr: errors.New("gone")}, marker: `"transform_followup"`, readsOn: 1, readsOff: 0},
		{name: "attachment lookup fails", message: "Was gilt?", files: conversationFiles{listErr: errors.New("db")}, marker: "Standard answer", readsOn: 1, readsOff: 1},
	}
	for i := range cases {
		c := &cases[i]
		t.Run(c.name, func(t *testing.T) {
			run := func(on bool, wantReads int32) (string, []string, []AddMessageParams, int32) {
				files := &conversationFiles{msgID: c.files.msgID, textErr: c.files.textErr, listErr: c.files.listErr}
				tw, fc := documentWiring(t, topicWiringOpts{agentOn: on, settings: c.settings}, files)
				out := tw.send(t, sendMessageRequest{Message: c.message, ParentMessageID: parityParent, SelectedFileIDs: c.selected})
				if n := len(fc.requests()); n != 0 {
					t.Fatalf("flag %v: the agent model was called %d times", on, n)
				}
				if got := files.reads.Load(); got != wantReads {
					t.Errorf("flag %v: %d attachment lookups, want %d", on, got, wantReads)
				}
				tw.mu.Lock()
				defer tw.mu.Unlock()
				reqs := slices.Clone(tw.requests)
				slices.Sort(reqs) // the post-response calls may run side by side
				added := slices.Clone(tw.h.store.(*parityStore).added)
				return out, reqs, added, tw.searches.Load()
			}
			wantOut, wantReqs, wantAdded, wantSearches := run(false, c.readsOff)
			gotOut, gotReqs, gotAdded, gotSearches := run(true, c.readsOn)
			if !strings.Contains(wantOut, c.marker) {
				t.Fatalf("the flag-off turn lacks %q:\n%s", c.marker, wantOut)
			}
			if gotOut != wantOut {
				t.Errorf("frames differ\n on: %s\noff: %s", gotOut, wantOut)
			}
			if len(wantReqs) == 0 || !slices.Equal(gotReqs, wantReqs) {
				t.Errorf("model requests differ\n on: %q\noff: %q", gotReqs, wantReqs)
			}
			if got, want := storedShape(gotAdded), storedShape(wantAdded); got != want {
				t.Errorf("stored messages differ\n on: %s\noff: %s", got, want)
			}
			if gotSearches != wantSearches {
				t.Errorf("searches: on %d, off %d", gotSearches, wantSearches)
			}
		})
	}
}

// A document of this or an earlier question of the branch brings the agent in,
// also for a reformat follow-up, and is loaded once.
func TestTopicAgentAnswersWithDocument(t *testing.T) {
	newFile := newAttachment{file: &userfiles.UserFile{ID: "uf2", OwnerUserID: "user1", Name: "neu.pdf"}, text: "Neu 5,00", tokens: 8}
	cases := []struct {
		name    string
		message string
		msgID   string
		in      func(*kbChatInput)
		wantDoc string
		texts   int32
	}{
		{name: "earlier question", message: "Was gilt?", msgID: "q1", wantDoc: "beleg.pdf", texts: 1},
		{name: "reformat", message: reformatQuestion, msgID: "q1", wantDoc: "beleg.pdf", texts: 1},
		{name: "this question", message: "Bitte prüfen", wantDoc: "neu.pdf",
			in: func(in *kbChatInput) {
				in.attachments, in.attachLimits = []newAttachment{newFile}, &attachmentLimits{budget: 1000, window: 100_000}
			}},
		{name: "regenerated question", message: "Bitte prüfen", msgID: "q9", wantDoc: "beleg.pdf", texts: 1,
			in: func(in *kbChatInput) {
				in.anchor.Regenerate = &regenerateTurn{UserMsg: MessageRow{ID: "q9", Role: "user", Content: "Bitte prüfen"}}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := &conversationFiles{msgID: c.msgID}
			tw, fc := documentWiring(t, topicWiringOpts{agentOn: true}, files)
			out := runKBChat(t, tw, c.message, nil, c.in)
			if len(fc.requests()) == 0 || tw.answers.Load() != 0 || tw.classifier.Load() != 0 || strings.Contains(out, "transform_followup") {
				t.Fatalf("the agent did not answer:\n%s", out)
			}
			if !strings.Contains(requestJSON(fc.requests()[0]), c.wantDoc) {
				t.Errorf("the agent does not see %s", c.wantDoc)
			}
			if files.reads.Load() > 1 || files.texts.Load() != c.texts {
				t.Errorf("documents loaded %d times, text read %d times, want 1 and %d", files.reads.Load(), files.texts.Load(), c.texts)
			}
		})
	}
}

// A document elsewhere in the chat, not on this branch, does not count.
func TestTopicAgentIgnoresDocumentOfOtherBranch(t *testing.T) {
	files := &conversationFiles{msgID: "q-other-branch"}
	tw, fc := documentWiring(t, topicWiringOpts{agentOn: true}, files)
	if out := runKBChat(t, tw, "Was gilt?", nil, nil); len(fc.requests()) != 0 || !strings.Contains(out, "Standard answer") {
		t.Fatalf("agent ran for a document of another branch:\n%s", out)
	}
}

// With a document, a narrowing file selection still leaves the turn to the
// standard path, which gets the document, loaded once.
func TestTopicAgentNarrowedTurnKeepsDocument(t *testing.T) {
	files := &conversationFiles{msgID: "q1"}
	tw, fc := documentWiring(t, topicWiringOpts{agentOn: true}, files)
	out := runKBChat(t, tw, "Was gilt?", []string{"other"}, nil)
	if len(fc.requests()) != 0 || !strings.Contains(out, "Standard answer") || !strings.Contains(out, "beleg.pdf") {
		t.Fatalf("want the standard answer with the document:\n%s", out)
	}
	if files.reads.Load() != 1 || files.texts.Load() != 1 {
		t.Errorf("documents loaded %d times, text read %d times, want once", files.reads.Load(), files.texts.Load())
	}
}

// storedShape is what the turn stored, without its timings.
func storedShape(added []AddMessageParams) string {
	rows := slices.Clone(added)
	for i := range rows {
		rows[i].Diagnostics = nil
		rows[i].Trajectory = slices.Clone(rows[i].Trajectory)
		for j := range rows[i].Trajectory {
			rows[i].Trajectory[j].DurationMs = 0
		}
	}
	raw, _ := json.Marshal(rows)
	return string(raw)
}

// topicOverrides are a topic's own settings.
type topicOverrides map[string]*string

func (o topicOverrides) ListKBOverrides(context.Context, string) (map[string]*string, error) {
	return o, nil
}

// A topic's own value wins over the global one, both ways.
func TestTopicAgentTopicOverridesGlobal(t *testing.T) {
	for _, c := range []struct {
		global    bool
		topic     string
		wantAgent bool
	}{{true, "false", false}, {false, "true", true}} {
		tw, fc := documentWiring(t, topicWiringOpts{agentOn: c.global}, &conversationFiles{msgID: "q1"})
		tw.h.kbConfigStore = topicOverrides{"chat_topic_agent_enabled": &c.topic}
		tw.send(t, sendMessageRequest{Message: "Was gilt?", ParentMessageID: parityParent})
		if got := len(fc.requests()) > 0; got != c.wantAgent {
			t.Errorf("global %v, topic %s: agent ran = %v", c.global, c.topic, got)
		}
	}
}

func runKBChat(t *testing.T, tw *topicWiring, message string, selected []string, change func(*kbChatInput)) string {
	t.Helper()
	ctx := kbaccess.WithAccess(auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1", Sources: kbaccess.SourcePermissions{ViewerSeeCitations: true}}, Role: kbaccess.RoleView})
	in := kbChatInput{body: sendMessageRequest{Message: message, Language: "de", SelectedFileIDs: selected}, chatID: "chat1", kbID: "kb1", userID: "user1"}
	if change != nil {
		change(&in)
	}
	w := httptest.NewRecorder()
	if err := tw.h.executeKBChat(tw.h.withTurnRecorders(ctx), w, in, &chatStream{w: w}); err != nil {
		t.Fatalf("executeKBChat: %v\n%s", err, w.Body.String())
	}
	return w.Body.String()
}

// failingRoleStore cannot read the role.
type failingRoleStore struct{ parityStore }

func (s *failingRoleStore) ChatRoleRequiresReasoning(context.Context, string, string) (bool, error) {
	return false, errors.New("db down")
}

// The agent thinks as the standard answer does: at the level the turn asked
// for, raised to "medium" in a role that requires reasoning; a failed read
// keeps the turn's level.
func TestTopicAgentRoleRequiresReasoning(t *testing.T) {
	for _, c := range []struct {
		name  string
		store Store
		body  sendMessageRequest
		want  string
	}{
		{"off, role requires", &reasoningRoleStore{required: true}, sendMessageRequest{}, "medium"},
		{"off, role does not", &reasoningRoleStore{}, sendMessageRequest{}, ""},
		{"high, role requires", &reasoningRoleStore{required: true}, sendMessageRequest{ReasoningEnabled: true, ReasoningLevel: "high"}, "high"},
		{"off, read fails", &failingRoleStore{}, sendMessageRequest{}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, chunks := smallTopic()
			tw := newTopicWiring(t, topicWiringOpts{agentOn: true, files: files, chunks: chunks, store: c.store, seeCitation: true})
			var asked []string
			modelFor := tw.h.topicAgent.modelFor
			tw.h.topicAgent.modelFor = func(ctx context.Context, kbID, reasoning string) (*adkbridge.Model, error) {
				asked = append(asked, reasoning)
				return modelFor(ctx, kbID, reasoning)
			}
			c.body.Message = "Was gilt?"
			if out := tw.send(t, c.body); !strings.Contains(out, "Agent answer.") {
				t.Fatalf("the agent did not answer:\n%s", out)
			}
			if !slices.Equal(asked, []string{c.want}) {
				t.Errorf("reasoning of the agent's model = %q, want %q", asked, c.want)
			}
		})
	}
}
