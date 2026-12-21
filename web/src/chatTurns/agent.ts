import type { ToolApproval } from '../types';
import { getKbPreview, PREVIEW_ROLE_HEADER } from '../preview/kbPreview';
import { API_BASE_URL, authFetch } from '../api';

/** The reply to a question (MCP's ElicitResult): the form's content, or a skip. */
export type ElicitationResult =
  | { action: 'accept'; content: Record<string, string | readonly string[]> }
  | { action: 'decline' | 'cancel' };

export interface AgentInterrupt {
  id: string;
  reason: string;
  message: string;
  toolCallId?: string;
  metadata?: {
    actions?: { id: string; label: string }[];
    tool?: string;
    allowChat?: boolean;
    /** A user_question interrupt's questions as an elicitation form (MCP/ACP `requestedSchema`). */
    requestedSchema?: unknown;
    request?: { toolConfirmation?: { payload?: unknown }; originalFunctionCall?: { name?: string; args?: Record<string, unknown> } };
  };
}

export function approvalTool(pause: AgentInterrupt) {
  return pause.metadata?.tool ?? pause.metadata?.request?.originalFunctionCall?.name ?? '';
}

/**
 * What "allow in this chat" covers: the tool, for a sub-agent the server's grant (its agent and tools), for a
 * skill script that one call, as its grant is bound to the script and arguments the card shows.
 */
export function approvalGrant(pause: AgentInterrupt) {
  if (approvalTool(pause) === 'run_skill_script') return pause.id;
  const payload = pause.metadata?.request?.toolConfirmation?.payload as { grantKey?: unknown } | null | undefined;
  return typeof payload?.grantKey === 'string' ? payload.grantKey : approvalTool(pause);
}

export type ToolDecision = { approved: true; scope: 'once' | 'chat' } | { approved: false };

export interface QuestionApproval extends ToolApproval {
  questionId: string;
}

export function approvalKey(approval: ToolApproval) {
  return JSON.stringify([approval.runId, approval.toolCallId]);
}

export interface AgentActivity {
  approvals: QuestionApproval[];
  /** Live decisions awaiting confirmation in a transcript read. */
  pending: QuestionApproval[];
  transcriptRevision?: number;
  // A refusal before admission does not include the numeric limit.
  stepLimit?: number | null;
}

interface AgentFile {
  id: string;
  name: string;
  mime: string;
  size: number;
}

export function agentAttachments(files: AgentFile[]) {
  return files.map(({ id, name, mime, size }) => ({ userFileId: id, name, mime, size }));
}

export interface AgentCheckpoint {
  files?: AgentFile[];
  interrupts?: AgentInterrupt[];
  runId: string;
  step_limit_reached?: { limit: number };
}

export interface AgentResume {
  interruptId: string;
  status: 'resolved' | 'cancelled';
  payload?: { actionId: string } | ElicitationResult | ToolDecision;
}

export function postAgentTurn(agentId: string, key: string, signal: AbortSignal, input: {
  threadId?: string;
  messages: { id: string; role: 'user'; content: string }[];
  forwardedProps: { language: string; kbId?: string; attachmentIds?: string[]; parentId?: string; regenerateOfMessageId?: string };
  resume?: AgentResume[];
}, kbId = input.forwardedProps.kbId) {
  const preview = getKbPreview();
  return authFetch(`${API_BASE_URL}/api/agents/${encodeURIComponent(agentId)}/agui/chat`, {
    method: 'POST', signal, headers: { ...(preview && preview.kbId === kbId && { [PREVIEW_ROLE_HEADER]: preview.role }), 'Content-Type': 'application/json', 'Idempotency-Key': `"${key}"` },
    body: JSON.stringify(input),
  });
}
