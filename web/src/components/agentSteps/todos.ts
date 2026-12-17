import type { AgentTodo } from '../../types';

/** The agent's task list tool (Claude's TodoWrite). */
export const TODO_TOOL = 'TodoWrite';

/** The key of the task list's one row in the work log (foldTodos). */
export const TODO_ROW = 'todos';

// The server's bounds (agentchat_todo.go): a list past them fails there, so it shows no list here either.
const MAX_TODOS = 50;
const MAX_TODO_RUNES = 300;
const STATUSES = new Set<AgentTodo['status']>(['pending', 'in_progress', 'completed']);

// Blank as Go's strings.TrimSpace sees it (Unicode White_Space): String.trim also strips U+FEFF and keeps U+0085.
const BLANK = /^\p{White_Space}*$/u;

function validText(value: unknown): value is string {
    return typeof value === 'string' && !BLANK.test(value) && Array.from(value).length <= MAX_TODO_RUNES;
}

/**
 * A TodoWrite call's list from its arguments (the JSON the call streamed),
 * with the server's rules (parseAgentTodos): undefined when the call cannot
 * succeed, [] for a list the call cleared.
 */
export function parseTodoArgs(raw: string): AgentTodo[] | undefined {
    let args: unknown;
    try { args = JSON.parse(raw); } catch { return undefined; }
    const todos = (args as { todos?: unknown } | null)?.todos;
    if (!Array.isArray(todos) || todos.length > MAX_TODOS) return undefined;
    const out: AgentTodo[] = [];
    for (const item of todos) {
        const { content, activeForm, status } = (item ?? {}) as Record<string, unknown>;
        if (!validText(content) || !validText(activeForm) || !STATUSES.has(status as AgentTodo['status'])) return undefined;
        out.push({ content, activeForm, status: status as AgentTodo['status'] });
    }
    return out;
}
