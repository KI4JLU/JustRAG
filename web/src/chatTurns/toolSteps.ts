import type { TrajectoryEvent } from '../types';
import { TODO_TOOL, parseTodoArgs } from '../components/agentSteps/todos';
import { BASH_TOOL, SEND_FILE_TOOL, sendFileText } from '../components/agentSteps/workspaceSteps';
import { ASK_TOOL, parseAnswers, parseQuestionTexts } from '../components/agentSteps/questions';
import { AGENT_TOOL } from '../components/agentSteps/subagents';
import { KB_SEARCH_TOOL } from '../components/agentSteps/buildSteps';

/** The agent's tool that recommends topics the user has not joined (Atlas#357). */
export const RECOMMEND_TOPIC_TOOL = 'recommend_topic';

// The framework's own calls and load_skill (a skill is its own step) are no tool rows.
const NOT_A_STEP = new Set(['adk_request_confirmation', 'adk_request_input', 'load_skill']);
// Calls whose arguments are code: the row names the tool only, as the stored step does.
const CODE_TOOLS = new Set(['code_exec', 'run_skill_script']);
// The server reads the whole arguments; past this a live row shows no preview.
const MAX_ARGS = 64 * 1024;
// A task list the server accepts can be longer (50 tasks, 300 characters per text, any JSON escaping): its own bound.
const MAX_TODO_ARGS = 512 * 1024;
const PREVIEW_BYTES = 200;
const encoder = new TextEncoder();

/** The first 200 UTF-8 bytes on a character boundary, as the server's truncatePreview cuts. */
function preview(text: string): string {
  if (encoder.encode(text).length <= PREVIEW_BYTES) return text;
  let out = '';
  let bytes = 0;
  for (const ch of text) {
    bytes += encoder.encode(ch).length;
    if (bytes > PREVIEW_BYTES) break;
    out += ch;
  }
  return out + '…';
}

// ADK's tool.ErrConfirmationRequired: the "result" of a call suspended for its approval.
const CONFIRMATION_REQUIRED = 'requires confirmation, please approve or reject';

/** Whether a tool response (the JSON of its response object) carries an `error`. */
function responseError(content: unknown): unknown {
  if (typeof content !== 'string' || !content.includes('"error"')) return undefined;
  try {
    const parsed: unknown = JSON.parse(content);
    return parsed && typeof parsed === 'object' && 'error' in parsed ? (parsed as { error: unknown }).error ?? true : undefined;
  } catch {
    return undefined;
  }
}

function awaitsConfirmation(content: unknown): boolean {
  const error = responseError(content);
  return typeof error === 'string' && error.endsWith(CONFIRMATION_REQUIRED);
}

/**
 * The live tool rows of an agent answer, from the AG-UI tool call events: a
 * call is an agent_tool_call step from its start, with its search text (or
 * address, or argument preview) once its arguments are complete, and its
 * result after it. The stored answer carries the same steps, built from the
 * agent's events (answerSteps on the server), and replaces these.
 */
export class ToolStepTracker {
  private args = new Map<string, string | undefined>();

  /** The trajectory with the event applied, or undefined when it adds nothing. */
  receive(event: Record<string, unknown>, steps: TrajectoryEvent[]): TrajectoryEvent[] | undefined {
    const id = event.toolCallId;
    if (typeof id !== 'string' || !id) return undefined;
    // A sub-agent's calls have ids of their own, which may repeat one of these.
    const at = steps.findIndex(step => !step.parent_call_id && step.decision === 'agent_tool_call' && step.tool_call_id === id);
    switch (event.type) {
      case 'TOOL_CALL_START': {
        const name = event.toolCallName;
        // A paused call starts again once approved: it keeps its row.
        if (typeof name !== 'string' || !name || NOT_A_STEP.has(name) || at !== -1) return undefined;
        this.args.set(id, '');
        return [...steps, { stage: 'decision', decision: 'agent_tool_call', reason: name, tool_call_id: id }];
      }
      case 'TOOL_CALL_ARGS': {
        const args = this.args.get(id);
        if (args !== undefined && typeof event.delta === 'string') {
          // Counted in UTF-8 bytes, as the bound says: a UTF-16 unit is at most three of them.
          const next = args + event.delta;
          const max = at !== -1 && (steps[at].reason === TODO_TOOL || steps[at].reason === ASK_TOOL || steps[at].reason === AGENT_TOOL) ? MAX_TODO_ARGS : MAX_ARGS;
          this.args.set(id, next.length * 3 <= max || encoder.encode(next).length <= max ? next : undefined);
        }
        return undefined;
      }
      case 'TOOL_CALL_END': {
        const raw = this.args.get(id);
        this.args.delete(id);
        // Code stays with its approval, as in the stored step: no preview of any of its arguments.
        if (at === -1 || !raw || CODE_TOOLS.has(steps[at].reason ?? '')) return undefined;
        if (steps[at].reason === TODO_TOOL) {
            // A task list is the step's list, as the stored step carries it; [] clears it (the
            // stored step omits an empty list), undefined arguments leave the list before it on screen.
            const todos = parseTodoArgs(raw);
            if (!todos) return undefined;
            return steps.map((s, i) => (i === at ? { ...s, todos } : s));
        }
        if (steps[at].reason === ASK_TOOL) {
          const questions = parseQuestionTexts(raw);
          return questions && steps.map((s, i) => (i === at ? { ...s, questions } : s));
        }
        let args: Record<string, unknown>;
        try { args = JSON.parse(raw); } catch { return undefined; }
        if (steps[at].reason === AGENT_TOOL) {
          // The short description; the prompt can be long.
          const text = typeof args?.description === 'string' ? args.description.trim() : '';
          return text ? steps.map((s, i) => (i === at ? { ...s, query: preview(text) } : s)) : undefined;
        }
        if (steps[at].reason === RECOMMEND_TOPIC_TOOL) {
          // The recommended topics, as the stored step carries them.
          const topics = Array.isArray(args?.topicIds) ? args.topicIds.filter((id): id is string => typeof id === 'string') : [];
          return topics.length ? steps.map((s, i) => (i === at ? { ...s, topics } : s)) : undefined;
        }
        if (steps[at].reason === SEND_FILE_TOOL) {
          const text = sendFileText(args);
          return text ? steps.map((s, i) => (i === at ? { ...s, query: preview(text) } : s)) : undefined;
        }
        // The server's order (answerStepBuilder): a search text, an address, a file path, a file pattern.
        // Of a Write, Edit or Bash call the server sends only the path or the command (workspaceArgs).
        const keys = steps[at].reason === BASH_TOOL ? ['command'] : ['query', 'q', 'question', 'url', 'file_path', 'pattern'];
        const text = keys.map(key => args?.[key]).find(v => typeof v === 'string' && v.trim());
        if (typeof text !== 'string' && (!args || !Object.keys(args).length)) return undefined;
        const step: TrajectoryEvent = typeof text === 'string' ? { ...steps[at], query: preview(text.trim()) } : { ...steps[at], args: preview(raw) };
        if (steps[at].reason === KB_SEARCH_TOOL && Array.isArray(args?.topicIds)) {
          // An agent's search names its topics, as the stored step does; a topic chat's has none.
          const topics = [...new Set(args.topicIds.filter((id): id is string => typeof id === 'string').map(id => id.trim().toLowerCase()))];
          if (topics.length) step.topics = topics;
        }
        return steps.map((s, i) => (i === at ? step : s));
      }
      case 'TOOL_CALL_RESULT': {
        if (at === -1 || steps.some(step => !step.parent_call_id && (step.decision === 'agent_tool_call_result' || step.decision === 'agent_tool_call_failed')
          && step.tool_call_id === id)) return undefined;
        // A call that waits for its approval has no result yet (the server's step list skips it too).
        if (awaitsConfirmation(event.content)) return undefined;
        // A response with an error failed, as the server's step list says (answerSteps).
        const decision = responseError(event.content) ? 'agent_tool_call_failed' : 'agent_tool_call_result';
        const answers = steps[at].reason === ASK_TOOL ? parseAnswers(event.content) : undefined;
        return [...steps, { stage: 'decision', decision, reason: steps[at].reason, tool_call_id: id, ...(answers && { answers }) }];
      }
      default:
        return undefined;
    }
  }
}

/**
 * The trajectory with streamed thinking added: to the reasoning step it
 * continues, or as a new one after a tool call, as the stored answer has it
 * (one reasoning step with its text per stretch of thinking).
 */
export function withThinking(steps: TrajectoryEvent[], delta: string): TrajectoryEvent[] {
  const last = steps[steps.length - 1];
  const continues = last?.stage === 'reasoning' && last.text !== undefined;
  // A new stretch starts with text, as the stored one does (whitespace-only parts are no stretch).
  if (!delta || (!continues && !delta.trim())) return steps;
  // The bound the server keeps (maxThinkingRunes): the stored thinking reads the same.
  const used = steps.reduce((n, step) => n + (step.stage === 'reasoning' ? runes(step.text ?? '') : 0), 0);
  let text = delta;
  if (used >= MAX_THINKING_RUNES) {
    if (continues) return steps;
    text = '…';
  } else if (used + runes(delta) > MAX_THINKING_RUNES) {
    text = [...delta].slice(0, MAX_THINKING_RUNES - used).join('') + '…';
  }
  if (continues) return [...steps.slice(0, -1), { ...last, text: last.text + text }];
  return [...steps, { stage: 'reasoning', text }];
}

/** CUSTOM: the text so far was a progress message, it goes on with the named tool call (agui.InterimTextEvent). */
export const INTERIM_TEXT_EVENT = 'justrag.interim_text.v1';

/** The steps with the text written before a tool call as a note, as the stored answer has it. Once per call: a reattached stream can repeat it. */
export function withNote(steps: TrajectoryEvent[], content: string | undefined, value: unknown): TrajectoryEvent[] {
  const text = content?.trim();
  const id = (value as { toolCallId?: unknown } | null)?.toolCallId;
  if (!text || typeof id !== 'string' || steps.some(step => step.stage === 'agent_note' && step.tool_call_id === id)) return steps;
  return [...steps, { stage: 'agent_note', text, tool_call_id: id }];
}

/** A checkpoint's text, without the one its steps already hold: the server keeps the last message until more text comes. */
export function unmovedText(content: string, steps: TrajectoryEvent[] | null | undefined): string {
  const note = steps?.filter(step => step.stage === 'agent_note').at(-1);
  return note && note.text === content.trim() ? '' : content;
}

/** The server's bound on one answer's thinking, in runes (maxThinkingRunes). */
export const MAX_THINKING_RUNES = 32000;

function runes(text: string): number {
  return Array.from(text).length;
}

/**
 * The thinking a reattached answer replays: after a reload the answer starts
 * from its stored steps, which the server builds from the agent's events and
 * which can already hold thinking the stream replays after its checkpoint.
 * A replayed reasoning message is held back while its text is part of those
 * stretches and dropped if it ends so; once it differs, all of it goes on.
 */
export class SeededThinking {
  private readonly seed: string;
  private readonly held = new Map<string, string>();
  private readonly passed = new Set<string>();

  constructor(steps: TrajectoryEvent[]) {
    this.seed = steps.filter(step => step.stage === 'reasoning' && step.text).map(step => step.text).join('\u0000');
  }

  /** The delta to show now; '' while it is held back. */
  receive(messageId: unknown, delta: string): string {
    const id = typeof messageId === 'string' ? messageId : '';
    if (!this.seed || !id || this.passed.has(id)) return delta;
    const held = (this.held.get(id) ?? '') + delta;
    if (this.seed.includes(held)) {
      this.held.set(id, held);
      return '';
    }
    this.held.delete(id);
    this.passed.add(id);
    return held;
  }
}

/** The steps of a failed answer as the retry that goes on with it shows them: without the time
 * worked, and a call that was still open reads as failed (the server tells the agent so too). */
export function continuedSteps(steps: TrajectoryEvent[] | undefined): TrajectoryEvent[] {
  const kept = (steps ?? []).filter(step => step.stage !== 'agent_worked');
  const key = (step: TrajectoryEvent) => `${step.parent_call_id ?? ''}/${step.tool_call_id}`;
  const settled = new Set(kept.filter(step => step.decision === 'agent_tool_call_result' || step.decision === 'agent_tool_call_failed').map(key));
  const open = kept.filter(step => step.decision === 'agent_tool_call' && step.tool_call_id && !settled.has(key(step)));
  return [...kept, ...open.map(({ reason, tool_call_id, parent_call_id }): TrajectoryEvent =>
    ({ stage: 'decision', decision: 'agent_tool_call_failed', reason, tool_call_id, ...(parent_call_id && { parent_call_id }) }))];
}
