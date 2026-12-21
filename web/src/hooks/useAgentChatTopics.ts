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
  // Counts the changes started: a read of the whole list that began before
  // one is older than what the screen shows.
  const edits = useRef(0);
  const inFlight = useRef(0);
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
      edits.current++;
      inFlight.current++;
      let res;
      try {
        res = method === 'PUT' ? await axios.put<{ topics: ChatTopic[] }>(url) : await axios.delete<{ topics: ChatTopic[] }>(url);
      } finally {
        inFlight.current--;
      }
      // Only this topic's row is taken from the answer: answers to two quick
      // changes can arrive in either order. The ref is updated at once, so a
      // second answer before React's render builds on the first. The entry on
      // screen may be another chat by then.
      const now = entryRef.current;
      if (now?.id === shown.id) {
        const next = { ...now, topics: withTopic(now.topics ?? [], kbId, res.data.topics) };
        entryRef.current = next;
        onEntry(next);
      }
      return true;
    } catch (err: unknown) {
      toast.error(userErrorMessage(err, t, { fallbackKey: 'agentTopicChangeFailed' }));
      return false;
    }
  }, [onEntry, t, toast]);

  const attach = useCallback((kbId: string) => change(kbId, 'PUT'), [change]);
  const stop = useCallback((kbId: string) => change(kbId, 'DELETE'), [change]);
  const clearPending = useCallback(() => setPending([]), []);
  /** Before a read of the chat's whole list: whether no change ran meanwhile (started before and still open, or since). */
  const readStarted = useCallback(() => {
    const at = edits.current;
    const busy = inFlight.current > 0;
    return () => !busy && inFlight.current === 0 && edits.current === at;
  }, []);
  return { topics, pending, attach, stop, clearPending, readStarted };
}

/** topics with kbId's row as answer has it (gone when answer lacks it). */
export function withTopic(topics: readonly ChatTopic[], kbId: string, answer: readonly ChatTopic[]): ChatTopic[] {
  const row = answer.find(topic => topic.kbId === kbId);
  if (!row) return topics.filter(topic => topic.kbId !== kbId);
  return topics.some(topic => topic.kbId === kbId) ? topics.map(topic => (topic.kbId === kbId ? row : topic)) : [...topics, row];
}
