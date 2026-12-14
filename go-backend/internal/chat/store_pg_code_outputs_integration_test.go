//go:build integration

// Integration test for LoadChatCodeOutputs: only topic_agent_tool outputs,
// only AI messages, only this chat. Skipped when DB_* env is unset.

package chat

import (
	"context"
	"reflect"
	"testing"
)

func TestPGStore_LoadChatCodeOutputs(t *testing.T) {
	pool := conflictTestPool(t)
	store := NewStore(pool)
	ctx := context.Background()
	chatID := seedChat(t, pool, "codeoutputs")
	otherID := seedChat(t, pool, "codeoutputs-other")

	add := func(chat, role string, steps []TrajectoryEvent) {
		t.Helper()
		if _, err := store.AddMessage(ctx, AddMessageParams{ChatID: chat, Role: role, Content: "x", Trajectory: steps}); err != nil {
			t.Fatalf("AddMessage: %v", err)
		}
	}
	add(chatID, "ai", []TrajectoryEvent{
		{Stage: "topic_agent_tool", Output: "first=1.00"},
		{Stage: "topic_agent_tool"},                // no output
		{Stage: "plan", Output: "not a tool step"}, // wrong stage
		{Stage: "topic_agent_tool", Output: "second=2.00"},
	})
	add(chatID, "ai", nil)
	add(chatID, "ai", []TrajectoryEvent{{Stage: "topic_agent_tool", Output: "third=3.00"}})
	add(otherID, "ai", []TrajectoryEvent{{Stage: "topic_agent_tool", Output: "other chat"}})

	got, err := store.LoadChatCodeOutputs(ctx, chatID)
	if err != nil {
		t.Fatalf("LoadChatCodeOutputs: %v", err)
	}
	want := []string{"first=1.00", "second=2.00", "third=3.00"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}
