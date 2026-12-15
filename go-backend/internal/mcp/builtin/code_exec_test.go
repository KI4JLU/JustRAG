package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/mcp"
)

func TestCodeExec(t *testing.T) {
	t.Parallel()
	on := func(context.Context) bool { return true }
	off := func(context.Context) bool { return false }
	args := func(code string) json.RawMessage {
		raw, err := json.Marshal(map[string]string{"code": code})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	largest := strings.Repeat("#", 256<<10)

	for _, tc := range []struct {
		name         string
		enabled      func(context.Context) bool
		unconfigured bool
		args         json.RawMessage
		wantCode     string // "" = refused
	}{
		{name: "switched off", enabled: off, args: args("print(1)")},
		{name: "no switch", args: args("print(1)")},
		{name: "not configured", enabled: on, unconfigured: true, args: args("print(1)")},
		{name: "empty", enabled: on, args: args(" \n\t")},
		{name: "257 KB", enabled: on, args: args(strings.Repeat("#", 257<<10))},
		{name: "not a string", enabled: on, args: json.RawMessage(`{"code":["print(1)"]}`)},
		{name: "256 KB", enabled: on, args: args(largest), wantCode: largest},
		// Cutting only the first line's indentation would break the code.
		{name: "passed on unchanged", enabled: on, args: args("  a = 1\n  print(a)\n"), wantCode: "  a = 1\n  print(a)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var ran []string
			run := func(_ context.Context, code string) (mcp.ToolResult, error) {
				ran = append(ran, code)
				return mcp.ToolResult{Text: "the result"}, nil
			}
			if tc.unconfigured {
				run = nil
			}
			res, err := NewCodeExec(run, tc.enabled).Handler.Invoke(context.Background(), tc.args)
			if tc.wantCode == "" {
				var visible *mcp.VisibleError
				if !errors.As(err, &visible) || visible.Msg == "" {
					t.Errorf("err = %v, want a VisibleError", err)
				}
				if len(ran) != 0 {
					t.Error("the code ran")
				}
				return
			}
			if err != nil || res.Text != "the result" {
				t.Errorf("got %q, %v", res.Text, err)
			}
			if len(ran) != 1 || ran[0] != tc.wantCode {
				t.Errorf("ran %d times or with changed code", len(ran))
			}
		})
	}
}

func TestCodeExecPassesErrorOn(t *testing.T) {
	t.Parallel()
	want := &mcp.VisibleError{Msg: "busy"}
	tool := NewCodeExec(
		func(context.Context, string) (mcp.ToolResult, error) { return mcp.ToolResult{}, want },
		func(context.Context) bool { return true })
	if _, err := tool.Handler.Invoke(context.Background(), json.RawMessage(`{"code":"1"}`)); err != want {
		t.Errorf("err = %v, want the executor's", err)
	}
}

func TestCodeExecDefinition(t *testing.T) {
	t.Parallel()
	tool := NewCodeExec(nil, nil)
	if tool.Name != "code_exec" || tool.Timeout != 5*time.Minute {
		t.Errorf("name %q, timeout %v", tool.Name, tool.Timeout)
	}
	if !json.Valid(tool.InputSchema) {
		t.Error("the input schema is not valid JSON")
	}
}
