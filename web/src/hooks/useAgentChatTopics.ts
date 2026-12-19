import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import type { ChatEntry, ChatTopic } from '../types';
import { userErrorMessage } from '../utils/userErrors';

/**
 * An agent chat's topics (Atlas#357). A chat that exists keeps them on the
 * server (PUT / DELETE /api/chats/{id}/topics/{kbId}); a new one holds the
 * topics picked for it until its first question carries them (`pending`,
 * sent as `topicIds`). Stopping keeps a topic in the chat's list: the agent
 * only no longer prefers it.
 */
export function useAgentChatTopics(entry: ChatEntry | null, onEntry: (entry: ChatEntry) => void) {
  const { t } = useTheme();
  const toast = useToast();
  const [pending, setPending] = useState<readonly string[]>([]);
  const entryRef = useRef(entry);
  useEffect(() => { entryRef.current = entry; }, [entry]);
  const topics: readonly ChatTopic[] = useMemo(
    () => (entry ? entry.topics ?? [] : pending.map(kbId => ({ kbId, addedBy: 'user' as const }))),
    [entry, pending]);

  const change = useCallback(async (kbId: string, method: 'PUT' | 'DELETE') => {
    const shown = entryRef.current;
    if (!shown) {
      setPending(prev => (method === 'PUT' ? (prev.includes(kbId) ? prev : [...prev, kbId]) : prev.filter(id => id !== kbId)));
      return true;
    }
    try {
      const url = `${API_BASE_URL}/api/chats/${encodeURIComponent(shown.id)}/topics/${encodeURIComponent(kbId)}`;
      const res = method === 'PUT' ? await axios.put<{ topics: ChatTopic[] }>(url) : await axios.delete<{ topics: ChatTopic[] }>(url);
      // The answer is the chat's list now; the entry on screen may be another chat by then.
      if (entryRef.current?.id === shown.id) onEntry({ ...entryRef.current, topics: res.data.topics });
      return true;
    } catch (err: unknown) {
      toast.error(userErrorMessage(err, t, { fallbackKey: 'agentTopicChangeFailed' }));
      return false;
    }
  }, [onEntry, t, toast]);

  const attach = useCallback((kbId: string) => change(kbId, 'PUT'), [change]);
  const stop = useCallback((kbId: string) => change(kbId, 'DELETE'), [change]);
  const clearPending = useCallback(() => setPending([]), []);
  return { topics, pending, attach, stop, clearPending };
}
