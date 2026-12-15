//go:build integration

// Integration test for LoadChatCodeOutputs: only code_exec and calculator outputs,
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
		{Stage: "decision", Decision: "agent_tool_call", Reason: "code_exec", Args: "print(1)"}, // no output
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "code_exec", Output: "first=1.00"},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "kb_search", Output: "not code"},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "code_exec", Output: "second=2.00"},
	})
	add(chatID, "ai", []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "calculator", Args: `{"expression":"9999.99/8"}`}, // no output
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "calculator", Output: "1249.99875"},
	})
	add(chatID, "ai", nil)
	add(chatID, "ai", []TrajectoryEvent{{Stage: "topic_agent_tool", Reason: "code_exec", Output: "third=3.00"}})
	add(otherID, "ai", []TrajectoryEvent{{Stage: "decision", Reason: "code_exec", Output: "other chat"}})

	got, err := store.LoadChatCodeOutputs(ctx, chatID)
	if err != nil {
		t.Fatalf("LoadChatCodeOutputs: %v", err)
	}
	want := []string{"first=1.00", "second=2.00", "1249.99875", "third=3.00"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}
