import { useCallback, useEffect, useState } from 'react';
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
export function useChatAgent(historicalId?: string, isAdmin = false) {
  const [agent, setAgent] = useState<ChatAgent | null | undefined>(undefined);
  const [historical, setHistorical] = useState<ChatAgent | null>(null);
  const [resolvedId, setResolvedId] = useState<string>();
  const [failed, setFailed] = useState(false);
  const [revision, setRevision] = useState(0);
  const retry = useCallback(() => setRevision(n => n + 1), []);
  useEffect(() => {
    window.addEventListener('justrag:agents-changed', retry);
    return () => window.removeEventListener('justrag:agents-changed', retry);
  }, [retry]);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let delay = 2000;
    const discover = async () => {
      try {
        const { data } = await axios.get<ChatAgent[]>(`${API_BASE_URL}/api/agents`, { signal: controller.signal });
        if (controller.signal.aborted) return;
        const available = data.find(a => a.id === 'atlas') ?? null;
        let readable: ChatAgent | null = null;
        if (!available && historicalId === 'atlas') {
          if (isAdmin) {
            const { data: agents } = await axios.get<{ id: string; settings: { name: string; description: string } }[]>(
              `${API_BASE_URL}/api/admin/agents`, { signal: controller.signal });
            const saved = agents.find(a => a.id === historicalId);
            if (saved) readable = { id: saved.id, name: saved.settings.name, description: saved.settings.description };
          } else {
            const { data: config } = await axios.get<Record<string, string>>(`${API_BASE_URL}/api/site-config`, { signal: controller.signal });
            if (config.agent_chat_enabled === 'true') readable = { id: historicalId, name: 'Atlas Agent', description: '' };
          }
        }
        if (controller.signal.aborted) return;
        setHistorical(readable);
        setAgent(available);
        setResolvedId(historicalId);
        setFailed(false);
      } catch (error) {
        if (controller.signal.aborted) return;
        if (axios.isAxiosError(error) && error.response?.status === 404) {
          setHistorical(null);
          setAgent(null);
          setResolvedId(historicalId);
          setFailed(false);
          return;
        }
        setFailed(true);
        timer = setTimeout(discover, delay);
        delay = Math.min(delay * 2, 60_000);
      }
    };
    void discover();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [revision, historicalId, isAdmin]);
  return { agent, historical: historicalId === resolvedId ? historical : null, resolvingHistory: historicalId !== resolvedId, failed, retry };
}
