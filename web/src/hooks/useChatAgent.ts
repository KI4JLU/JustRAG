import { useEffect, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import type { ChatEntry } from '../types';

export interface ChatAgent {
  id: string;
  name: string;
  description: string;
}

export interface AgentChatTarget {
  agentId: string;
  kbId?: string;
  onAdmitted: (row: ChatEntry) => void;
  onKbMismatch: () => void;
  onKbUnavailable: () => void;
}

/** Discovery is scoped to the signed-in user. An older server may lack this route. */
export function useChatAgent() {
  const [agent, setAgent] = useState<ChatAgent | null | undefined>(undefined);
  useEffect(() => {
    const controller = new AbortController();
    axios.get<ChatAgent[]>(`${API_BASE_URL}/api/agents`, { signal: controller.signal })
      .then(({ data }) => {
        if (!controller.signal.aborted) setAgent(Array.isArray(data) ? data.find(a => a.id === 'atlas') ?? null : null);
      }).catch(() => { if (!controller.signal.aborted) setAgent(null); });
    return () => controller.abort();
  }, []);
  return agent;
}
