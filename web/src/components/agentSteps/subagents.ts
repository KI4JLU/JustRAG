import type { TrajectoryEvent } from '../../types';

/** The tool that starts a general-purpose sub-agent (Claude's Agent). */
export const AGENT_TOOL = 'Agent';

/** The live event of one step of a sub-agent; its value is the step the stored answer carries. */
export const SUBAGENT_STEP_EVENT = 'justrag.subagent_step.v1';

/** Whether a call of this tool is a sub-agent at work: Agent or a plugin's own sub-agent. */
export function isSubagentTool(tool: string | undefined): boolean {
    return tool === AGENT_TOOL || !!tool?.startsWith('delegate_');
}

/** The answer's own steps, and the steps of its sub-agents by the call that started each (as steps of their own, without it). */
export function splitNested(events: TrajectoryEvent[]): { own: TrajectoryEvent[]; nested: Map<string, TrajectoryEvent[]> } {
    const nested = new Map<string, TrajectoryEvent[]>();
    const own: TrajectoryEvent[] = [];
    for (const e of events) {
        const { parent_call_id: parent, ...step } = e;
        if (!parent) own.push(e);
        else if (nested.has(parent)) nested.get(parent)!.push(step);
        else nested.set(parent, [step]);
    }
    return { own, nested };
}

const RESULTS = new Set(['agent_tool_call_result', 'agent_tool_call_failed']);

/**
 * The trajectory with a sub-agent's live step added: a nested step, or the
 * early end of the call itself (no parent_call_id). A stream replayed after a
 * reload repeats steps the stored ones already have; undefined adds nothing.
 */
export function withSubagentStep(steps: TrajectoryEvent[], value: unknown): TrajectoryEvent[] | undefined {
    const step = value as TrajectoryEvent | null;
    if (!step || typeof step.stage !== 'string' || !step.tool_call_id) return undefined;
    const ended = RESULTS.has(step.decision ?? '');
    const known = steps.some(s => s.tool_call_id === step.tool_call_id && s.parent_call_id === step.parent_call_id
        && s.stage === step.stage && (ended ? RESULTS.has(s.decision ?? '') : s.decision === step.decision));
    return known ? undefined : [...steps, step];
}
