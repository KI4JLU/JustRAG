import { createContext, type ReactNode } from 'react';
import type { ToolApproval } from '../../types';

/**
 * The approvals of one answer's tool calls, by tool call id: a tool row in
 * the step list shows its call's approval as a badge. Empty outside an agent
 * chat answer.
 */
export const StepApprovalsContext = createContext<ReadonlyMap<string, ToolApproval> | null>(null);

/**
 * A paused answer's pending decision: the card, shown in the step list under
 * the row of the call it is about (or after the steps when it is about no
 * call), which stays open while the card waits.
 */
export interface PendingStep {
    card: ReactNode;
    toolCallIds: ReadonlySet<string>;
}

export const PendingStepContext = createContext<PendingStep | null>(null);
