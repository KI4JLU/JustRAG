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
  /** The topics a new chat starts with (Atlas#357): sent with its first question. */
  topicIds?: readonly string[];
  onAdmitted: (row: ChatEntry) => void;
  /** A branch of the open chat was made (fork, new answer, edited question). `open`: the view moves to it;
   *  otherwise the user went elsewhere meanwhile and it only joins the history. */
  onBranched?: (row: ChatEntry, open: boolean) => void;
  onKbMismatch: () => void;
  onKbUnavailable: () => void;
}

/** Discovery is scoped to the signed-in user. An older server may lack this route. */
export function useChatAgent() {
  const [agent, setAgent] = useState<ChatAgent | null | undefined>(undefined);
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
        setAgent(available);
        setFailed(false);
      } catch (error) {
        if (controller.signal.aborted) return;
        if (axios.isAxiosError(error) && error.response?.status === 404) {
          setAgent(null);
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
  }, [revision]);
  return { agent, failed, retry };
}
