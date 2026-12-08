//go:build integration

package adkbridge

import (
	"bytes"
	"encoding/json"
	"testing"

	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/session/sessiontestsuite"
	"google.golang.org/genai"
)

// TestPGSessionServiceConformance runs ADK's own session-service conformance
// suite against our pgx implementation.
func TestPGSessionServiceConformance(t *testing.T) {
	sessiontestsuite.RunServiceTests(t, sessiontestsuite.SuiteOptions{SupportsUserProvidedSessionID: true},
		func(t *testing.T) session.Service {
			return NewPGSessionService(isolatedPool(t, "0082_adk_sessions.sql"))
		})
}

func TestPGSessionCompactionRoundTrip(t *testing.T) {
	ctx := t.Context()
	svc := NewPGSessionService(isolatedPool(t, "0082_adk_sessions.sql"))
	created, err := svc.Create(ctx, &session.CreateRequest{AppName: "agentchat", UserID: "owner", SessionID: "thread"})
	if err != nil {
		t.Fatal(err)
	}
	raw := session.NewEvent(ctx, "run")
	raw.Content = genai.NewContentFromText("[7] handbook.pdf", genai.RoleUser)
	if err := svc.AppendEvent(ctx, created.Session, raw); err != nil {
		t.Fatal(err)
	}
	summary := session.NewEvent(ctx, "run")
	summary.Actions.Compaction = &session.EventCompaction{
		StartTimestamp: raw.Timestamp, EndTimestamp: raw.Timestamp,
		CompactedContent: genai.NewContentFromText("Use [7] handbook.pdf", genai.RoleModel),
		ExcludedEvents:   []session.EventRef{{InvocationID: "pending", Timestamp: raw.Timestamp}},
	}
	if err := svc.AppendEvent(ctx, created.Session, summary); err != nil {
		t.Fatal(err)
	}
	// A rejected duplicate must not change the live prompt either.
	if err := svc.AppendEvent(ctx, created.Session, summary); err == nil || created.Session.Events().Len() != 2 {
		t.Fatal("failed append changed the live session")
	}
	got, err := svc.Get(ctx, &session.GetRequest{AppName: "agentchat", UserID: "owner", SessionID: "thread"})
	if err != nil {
		t.Fatal(err)
	}
	events := got.Session.Events()
	// Compared as JSON: a time.Time read back in UTC is not DeepEqual to the local one it was written from.
	want, _ := json.Marshal(summary.Actions.Compaction)
	have, _ := json.Marshal(events.At(1).Actions.Compaction)
	if events.Len() != 2 || events.At(0).ID != raw.ID || !bytes.Equal(have, want) {
		t.Fatalf("unexpected replay: %s, want %s", have, want)
	}
}
