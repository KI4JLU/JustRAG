import { createContext } from 'react';

/** The code one code call ran: `code` for code_exec, the script call's `args` for run_skill_script. */
export interface ToolCode {
    tool: string;
    code?: string;
    args?: unknown;
}

/**
 * Loads a finished code call's code by its call id (GET
 * /chats/{id}/tool-calls/{callId}/code); null where steps have no code to
 * show (outside an agent chat). The step list carries no code itself.
 */
export const ToolCodeContext = createContext<((toolCallId: string) => Promise<ToolCode>) | null>(null);

/** The calls whose step can show the code they ran. */
export const CODE_TOOLS: ReadonlySet<string> = new Set(['code_exec', 'run_skill_script']);
