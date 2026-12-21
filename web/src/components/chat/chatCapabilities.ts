import type { Message } from '../../types';
import { isSubagentTool } from '../agentSteps/subagents';

// A delegation carries the plugin agent's name between a prefix and a hash.
const CAPABILITY = /^(delegate|mcp)_([a-zA-Z0-9_-]{1,30})_[0-9a-f]{20}$/;

export interface SkillUse {
  /** The skill's name. */
  name: string;
  /** In how many answers it was loaded. */
  count: number;
}

/**
 * The skills the chat loaded, in the order first loaded, counted once per
 * answer: its `agent_skill_load` steps, which a skill called with `/<skill>`
 * gets too (a command without a skill loads nothing). The steps carry the
 * skill's name only, so two plugins' skills of one name count as one.
 */
export function chatSkills(messages: readonly Message[]): SkillUse[] {
  const uses = new Map<string, number>();
  for (const message of messages) {
    if (message.role !== 'ai') continue;
    const used = new Set<string>();
    for (const event of message.trajectory ?? []) {
      const name = event.stage === 'agent_skill_load' ? event.query?.trim() : '';
      if (name) used.add(name);
    }
    for (const name of used) uses.set(name, (uses.get(name) ?? 0) + 1);
  }
  return [...uses].map(([name, count]) => ({ name, count }));
}

/** Whether the agent searched the chat's topic (a `kb_search` call), its own or a subagent's. */
export function chatSearchedTopic(messages: readonly Message[]): boolean {
  return messages.some(message => message.role === 'ai' && (message.trajectory ?? [])
    .some(event => event.decision === 'agent_tool_call' && event.reason === 'kb_search'));
}

export type SubagentState = 'running' | 'waiting' | 'done' | 'failed' | 'stopped';

export interface SubagentRun {
  /** The call that started it. */
  id: string;
  /** The tool: `Agent` or a plugin's `delegate_<name>_<hash>`. */
  tool: string;
  /** What it was asked to do (the Agent's description) or the plugin agent's name; empty when neither is known. */
  name: string;
  state: SubagentState;
}

const RESULTS: Record<string, SubagentState> = { agent_tool_call_result: 'done', agent_tool_call_failed: 'failed' };

/**
 * Every subagent the agent started in the chat, one per call, oldest first,
 * from the answers' stored steps. A call without its result is still at work
 * in the answer being written (`turn`), and was stopped in any other.
 */
export function chatSubagents(messages: readonly Message[], turn: 'answering' | 'waiting' | 'settled'): SubagentRun[] {
  const runs: SubagentRun[] = [];
  const lastAnswer = messages.reduce((last, message, index) => message.role === 'ai' ? index : last, -1);
  messages.forEach((message, index) => {
    if (message.role !== 'ai' || !message.trajectory) return;
    const open = new Map<string, SubagentRun>();
    for (const event of message.trajectory) {
      const id = event.tool_call_id;
      // A subagent's own steps carry its call as their parent: they are its work, not new runs.
      if (!id || event.parent_call_id) continue;
      if (event.decision === 'agent_tool_call' && isSubagentTool(event.reason) && !open.has(id)) {
        const plugin = CAPABILITY.exec(event.reason ?? '');
        const run: SubagentRun = { id, tool: event.reason ?? '', name: (plugin ? plugin[2] : event.query?.trim()) ?? '', state: 'stopped' };
        open.set(id, run);
        runs.push(run);
      } else if (event.decision && RESULTS[event.decision] && open.has(id)) {
        open.get(id)!.state = RESULTS[event.decision];
        open.delete(id);
      }
    }
    // Only the transcript's closing answer is the one being written: one before a newer question is over.
    const unsettled: SubagentState = index === lastAnswer && index === messages.length - 1 && turn !== 'settled' ? (turn === 'answering' ? 'running' : 'waiting') : 'stopped';
    for (const run of open.values()) run.state = unsettled;
  });
  return runs;
}
