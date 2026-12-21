import { useEffect, useState } from 'react';
import { API_BASE_URL, authFetch } from '../api';

/** A skill a `/command` at the start of a message loads (GET /api/agents/{id}/skills). */
export interface AgentSkill {
  /** What follows the slash: the name, or `<plugin UUID>/<name>` for a name two plugins define. */
  command: string;
  name: string;
  description: string;
  plugin_id: string;
  plugin_name: string;
  /** Ships with Atlas. */
  platform: boolean;
}

export interface AgentSkillsState {
  /** `loading` keeps the last list, if any, while it is read again. */
  status: 'idle' | 'loading' | 'loaded' | 'failed';
  skills?: AgentSkill[];
}

type Held = AgentSkillsState & { agentId: string; wasOpen: boolean; read: number };

/**
 * The agent's skills. Read each time the picker opens (`open` turns true),
 * keeping the last list on screen meanwhile, so a plugin switched on or off
 * since shows up; `prefetch` reads once while nothing was read yet (a draft
 * that starts with a skill). A failed read is tried again at the next open.
 * Each read has its number: an answer to an earlier one is dropped.
 */
export function useAgentSkills(agentId: string, open: boolean, prefetch = false): AgentSkillsState {
  const [held, setHeld] = useState<Held>({ status: 'idle', agentId, wasOpen: false, read: 0 });
  let current: Held = held.agentId === agentId ? held : { status: 'idle', agentId, wasOpen: false, read: held.read };
  if ((open && !current.wasOpen) || (prefetch && current.status === 'idle')) {
    current = { ...current, status: 'loading', read: current.read + 1 };
  }
  if (current.wasOpen !== open) current = { ...current, wasOpen: open };
  // Adjusting state while rendering: the read starts in the same pass.
  if (current !== held) setHeld(current);
  const read = current.status === 'loading' ? current.read : 0;
  useEffect(() => {
    if (!read) return;
    const settle = (next: AgentSkillsState) => setHeld(h => (h.agentId === agentId && h.read === read
      ? { ...h, ...next, skills: next.skills ?? h.skills } : h));
    authFetch(`${API_BASE_URL}/api/agents/${encodeURIComponent(agentId)}/skills`)
      .then(res => (res.ok ? res.json() as Promise<AgentSkill[]> : Promise.reject(new Error(`skills ${res.status}`))))
      .then(skills => settle({ status: 'loaded', skills }), () => settle({ status: 'failed' }));
  }, [agentId, read]);
  return current;
}

/** What is typed after a leading slash while the first word is still being typed; else null. */
export function slashQuery(text: string): string | null {
  const match = /^\/(\S*)$/.exec(text);
  return match ? match[1] : null;
}

/** Skills whose command or description contains the query, Atlas's own first (the server's order). */
export function matchSkills(skills: readonly AgentSkill[], query: string): AgentSkill[] {
  const q = query.toLowerCase();
  if (!q) return [...skills];
  return skills.filter(s => s.command.toLowerCase().includes(q) || s.description.toLowerCase().includes(q));
}

/** The command of a leading `/<command> ` (a chosen skill), else null. */
export function chipCommand(text: string): string | null {
  const match = /^\/(\S+) /.exec(text);
  return match ? match[1] : null;
}

// The server's skill command (agentplugin_runtime.go skillCommandPattern):
// a skill identifier, optionally behind a plugin UUID, then whitespace or the end.
const SENT_SKILL = /^\/((?:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\/)?[a-z][a-z0-9_-]{0,31})(?:\s+|$)/;

/** A sent question split into the skill it called (`/<command>` first) and the rest. */
export function sentSkill(text: string): { command: string; rest: string } | null {
  const match = SENT_SKILL.exec(text);
  return match ? { command: match[1], rest: text.slice(match[0].length) } : null;
}

/** The draft split into the chosen skill's prefix (`/<chip> `) and the rest. */
export function splitSkill(text: string, chip: string | null): { prefix: string; rest: string } {
  const prefix = chip ? `/${chip} ` : '';
  return prefix && text.startsWith(prefix) ? { prefix, rest: text.slice(prefix.length) } : { prefix: '', rest: text };
}
