package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/logctx"
)

// This file keeps an agent from being stuck: it notices when the agent goes
// round in circles, and makes it answer before its time is up.

const (
	// A call that returned the same result this often carries a notice.
	repeatNotice = 3
	// Once it returned the same result this often, it no longer runs.
	repeatRefuse = 6
	// After this many refused repeats of one call the agent must answer.
	repeatStop = 3
	// repeatWindow is how many calls may lie between two repeats. Reading a
	// file again much later is normal work, also after a compaction.
	repeatWindow = 8
)

const (
	repeatNoticeText  = "This call returned the same result %d times in a row. Do not repeat it: use the result, or try something different."
	repeatRefusedText = "This call did not run: it has returned the same result every time. Use that result, try something different, or finish your answer."
	wrapUpToolText    = "This call did not run: there is no time left for it. Finish your answer with what you have."

	repeatStopInstruction = "You kept calling tools without any progress, so you have no more tools. Write your final answer now from what you have, and say briefly what you could not find out or do."
	wrapUpInstruction     = "Your time is almost up. Start no new research. Finish what you are writing, hand over finished files, and then write your final answer from what you have. Say briefly what is missing."
	lastCallInstruction   = "Your time is up and you have no more tools. Write your final answer now from what you have, and say briefly what is missing."
	continueInstruction   = " Tell the user that they can ask you to go on from here."
)

// toolRepeatGuard notices a call that is made again and again with the same input
// and the same result. The zero value is ready; it is safe for concurrent use.
type toolRepeatGuard struct {
	mu    sync.Mutex
	seq   int
	calls map[string]*repeatedCall
	stop  bool
	// capRounds counts the rounds with calls past a cap.
	capRounds int
}

type repeatedCall struct {
	result        [sha256.Size]byte
	same, refused int
	last          int // seq of the latest one
}

// repeatKey identifies a call.
func repeatKey(name string, args map[string]any) string {
	if args == nil {
		args = map[string]any{} // a call without arguments has one key
	}
	raw, _ := json.Marshal(args)
	return name + "\x00" + string(raw)
}

// refuse reports whether the call must not run.
func (g *toolRepeatGuard) refuse(name string, args map[string]any) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.calls[repeatKey(name, args)]
	if c == nil || c.same < repeatRefuse || g.seq-c.last > repeatWindow {
		return false
	}
	g.seq++
	c.last = g.seq
	c.refused++
	g.stop = g.stop || c.refused >= repeatStop
	return true
}

// ran records a call that ran and returns how often in a row it has now
// returned this result.
func (g *toolRepeatGuard) ran(name string, args, result map[string]any, err error) int {
	raw, _ := json.Marshal(result)
	if err != nil {
		raw = []byte(err.Error())
	}
	sum, key := sha256.Sum256(raw), repeatKey(name, args)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	c := g.calls[key]
	if c == nil || c.result != sum || g.seq-1-c.last > repeatWindow {
		if g.calls == nil {
			g.calls = map[string]*repeatedCall{}
		}
		c = &repeatedCall{result: sum}
		g.calls[key] = c
	}
	c.same++
	c.last = g.seq
	return c.same
}

// capped records a round in which the model asked for tools past their cap; a
// model that does so again and again gets no further either.
func (g *toolRepeatGuard) capped() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.capRounds++
	g.stop = g.stop || g.capRounds >= repeatStop
}

func (g *toolRepeatGuard) stopped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stop
}

// wrapUpPhase is how far an agent is in ending its work.
type wrapUpPhase int

const (
	working   wrapUpPhase = iota
	finishing             // writes and hands over what it has; no new research
	answering             // no tools at all
)

// wrapUp is the phase of the agent's current model call. The zero value is
// ready; it is safe for concurrent use.
type wrapUp struct {
	mu      sync.Mutex
	phase   wrapUpPhase
	reserve time.Duration
}

// advance returns the phase at ctx's deadline. The time kept for the answer is
// at most a fifth of the run, so a short limit leaves time to work.
func (w *wrapUp) advance(ctx context.Context, looping bool) wrapUpPhase {
	w.mu.Lock()
	defer w.mu.Unlock()
	if looping {
		w.phase = answering
	}
	if ctx == nil {
		return w.phase
	}
	if end, ok := ctx.Deadline(); ok {
		left := time.Until(end)
		if w.reserve == 0 {
			w.reserve = min(adkbridge.AnswerReserve, left/5)
		}
		switch {
		case left < w.reserve/3:
			w.phase = answering
		case left < w.reserve:
			w.phase = max(w.phase, finishing)
		}
	}
	return w.phase
}

func (w *wrapUp) current() wrapUpPhase {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.phase
}

// dispatch reports whether a call of tool name may start now: the model may
// have asked for it before the time for new work ended.
func (w *wrapUp) dispatch(ctx context.Context, name string) bool {
	if !w.allows(name) {
		return false
	}
	if ctx == nil || finishingTool(name) {
		return true
	}
	end, ok := ctx.Deadline()
	w.mu.Lock()
	defer w.mu.Unlock()
	return !ok || w.reserve == 0 || time.Until(end) >= w.reserve
}

// allows reports whether tool name may be offered in the current phase.
func (w *wrapUp) allows(name string) bool {
	switch w.current() {
	case answering:
		return false
	case finishing:
		return finishingTool(name)
	}
	return true
}

// finishingTool are the quick tools that bring an answer to its end: the
// report's file, its handover and the task list.
func finishingTool(name string) bool {
	return fileTool(name) || name == todoWriteToolName
}

// wrapUp removes the tools the agent may no longer use and tells it why.
func (b *toolCallBudget) wrapUp(ctx context.Context, cfg *genai.GenerateContentConfig) {
	b.mu.Lock()
	if b.refusedByCap {
		b.refusedByCap = false
		b.repeats.capped()
	}
	b.mu.Unlock()
	looping, before := b.repeats.stopped(), b.ending.current()
	phase := b.ending.advance(ctx, looping)
	if phase == working {
		return
	}
	text := wrapUpInstruction
	switch {
	case looping:
		text = repeatStopInstruction
	case phase == answering:
		text = lastCallInstruction
	}
	if !b.child {
		text += continueInstruction
	}
	if phase != before && ctx != nil {
		logctx.From(ctx).Warn("agentchat: the agent has to finish", "looping", looping, "no_tools", phase == answering, "sub_agent", b.child)
	}
	system := &genai.Content{Role: genai.RoleUser}
	if cfg.SystemInstruction != nil {
		*system = *cfg.SystemInstruction
	}
	system.Parts = append(slices.Clone(system.Parts), genai.NewPartFromText("\n\n"+text))
	cfg.SystemInstruction = system

	var kept []*genai.Tool
	for _, t := range cfg.Tools {
		if t == nil {
			continue
		}
		c := *t
		c.FunctionDeclarations = slices.DeleteFunc(slices.Clone(t.FunctionDeclarations), func(d *genai.FunctionDeclaration) bool {
			return d == nil || !b.ending.allows(d.Name)
		})
		if len(c.FunctionDeclarations) > 0 {
			kept = append(kept, &c)
		}
	}
	cfg.Tools = kept
}

// afterModel drops the calls of a model that asks for tools it no longer has,
// so that its text ends the run. A run never ends without a word.
func (b *toolCallBudget) afterModel(_ agent.Context, resp *model.LLMResponse, _ error) (*model.LLMResponse, error) {
	if b.ending.current() == answering && resp != nil && resp.Content != nil && !resp.Partial {
		resp.Content.Parts = slices.DeleteFunc(resp.Content.Parts, func(p *genai.Part) bool { return p != nil && p.FunctionCall != nil })
		if !hasText(resp) {
			text := b.noAnswer
			if text == "" {
				text = agentTextsEN.noAnswer
			}
			resp.Content.Parts = append(resp.Content.Parts, genai.NewPartFromText(text))
		}
	}
	return nil, nil
}

// afterTool caps the result and notes a repeated one.
func (b *toolCallBudget) afterTool(ctx agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	out, outErr := capAgentToolResult(ctx, t, args, result, err, b.results)
	if b.progress != nil && outErr == nil && out != nil {
		if run := subagentRunFrom(ctx); b.child && run != nil {
			run.callEnded(ctx, ctx.FunctionCallID(), t.Name(), out)
		} else if !b.child && out["error"] == nil {
			b.progress.result(ctx, ctx.FunctionCallID(), out, b.results.pagesOf(out)...)
		}
	}
	return b.noteRepeat(ctx, t, args, result, out, err, outErr)
}

// afterTopicTool is afterTool for a topic's agent, whose results have no cap.
func (b *toolCallBudget) afterTopicTool(ctx agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	return b.noteRepeat(ctx, t, args, result, result, err, err)
}

func (b *toolCallBudget) noteRepeat(ctx context.Context, t tool.Tool, args, result, out map[string]any, err, outErr error) (map[string]any, error) {
	// A file a sub-agent writes can cite the numbers it was given.
	b.progress.save(ctx, fileTool(t.Name()))
	if msg := result["error"]; msg == repeatRefusedText || msg == wrapUpToolText || errors.Is(err, tool.ErrConfirmationRequired) {
		return out, outErr
	}
	if n := b.repeats.ran(t.Name(), args, b.results.withoutPaths(out), outErr); n >= repeatNotice && out != nil {
		out = maps.Clone(out)
		out["notice"] = fmt.Sprintf(repeatNoticeText, n)
	}
	return out, outErr
}
