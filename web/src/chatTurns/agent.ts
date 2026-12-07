import { API_BASE_URL, authFetch } from '../api';

export interface AgentInterrupt {
  id: string;
  reason: string;
  message: string;
  metadata?: { actions?: { id: string; label: string }[] };
}

export interface AgentResume {
  interruptId: string;
  status: 'resolved' | 'cancelled';
  payload?: { actionId: string };
}

export function postAgentTurn(agentId: string, key: string, signal: AbortSignal, input: {
  threadId?: string;
  messages: { id: string; role: 'user'; content: string }[];
  forwardedProps: { language: string; kbId?: string };
  resume?: AgentResume[];
}) {
  return authFetch(`${API_BASE_URL}/api/agents/${encodeURIComponent(agentId)}/agui/chat`, {
    method: 'POST', signal, headers: { 'Content-Type': 'application/json', 'Idempotency-Key': `"${key}"` },
    body: JSON.stringify(input),
  });
}
