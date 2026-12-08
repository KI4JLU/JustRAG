import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { API_BASE_URL, authFetch } from '../api';
import { useChatTurns } from '../chatTurns/context';
import { PREVIEW_ROLE_HEADER, useKbPreview } from '../preview/kbPreview';
import type { ChatTurnSummary } from '../types';
import { errorInfo, httpErrorFrom, type ErrorInfo } from '../utils/userErrors';

export interface ContextCompaction {
  id: string;
  through: string;
  at: string;
  summary?: string;
  counts: { messages: number; files: number; sources: number; tokensBefore?: number; tokensAfter?: number };
}

export interface AgentContextSnapshot {
  enabled: boolean;
  usedPercent: number;
  thresholdPercent: number;
  shares: Record<'instructions' | 'history' | 'kb' | 'tools' | 'free', number>;
  messageCount: number;
  toolCallCount: number;
  /** Every tool that answered in the thread, with its count; absent from an older server. */
  toolUse?: { name: string; count: number }[];
  compactions: ContextCompaction[];
}

interface ContextResult {
  scope: string;
  snapshot?: AgentContextSnapshot;
  loadError?: ErrorInfo;
  actionError?: ErrorInfo;
}

export function useAgentContext(chatId: string | undefined, kbId: string | undefined, turn?: ChatTurnSummary | null) {
  const turns = useChatTurns();
  const turnId = turn?.id;
  const subscribe = useCallback((fn: () => void) => chatId && turns ? turns.subscribeAnswers(chatId, fn) : () => {}, [chatId, turns]);
  const read = useCallback(() => chatId && turnId ? turns?.chatAnswers(chatId)?.get(turnId)?.contextProgress : undefined, [chatId, turns, turnId]);
  const progress = useSyncExternalStore(subscribe, read);
  const preview = useKbPreview();
  const role = preview && preview.kbId === kbId ? preview.role : null;
  const scope = JSON.stringify([chatId, kbId, role]);
  const [result, setResult] = useState<ContextResult>();
  const [pending, setPending] = useState<string>();
  const [summarized, setSummarized] = useState<{ scope: string; id: string }>();
  const reads = useRef<AbortController | null>(null);
  const write = useRef<AbortController | null>(null);
  const current = result?.scope === scope ? result : undefined;
  const [retry, setRetry] = useState(0);

  const request = useCallback(async (signal: AbortSignal, compact = false) => {
    if (!chatId) throw new Error('Missing context chat ID');
    const url = `${API_BASE_URL}/api/chats/${encodeURIComponent(chatId)}/context`;
    const res = await authFetch(compact ? url + '/compact' : url, {
      method: compact ? 'POST' : 'GET', signal, headers: role ? { [PREVIEW_ROLE_HEADER]: role } : undefined,
    });
    if (!res.ok) throw await httpErrorFrom(res);
    return await res.json() as AgentContextSnapshot;
  }, [chatId, role]);

  useEffect(() => {
    if (!chatId) return;
    const controller = new AbortController();
    reads.current = controller;
    void request(controller.signal).then(snapshot => {
      if (!controller.signal.aborted) setResult({ scope, snapshot });
    }).catch(error => {
      if (!controller.signal.aborted) setResult({ scope, loadError: errorInfo(error) });
    });
    return () => controller.abort();
  }, [chatId, scope, request, progress?.refreshKey, turn?.revision, retry]);

  useEffect(() => () => write.current?.abort(), [scope]);
  const compact = async () => {
    if (!chatId || (write.current && !write.current.signal.aborted) || turn?.status === 'running') return true;
    const controller = new AbortController();
    write.current = controller;
    const priorRead = reads.current;
    priorRead?.abort();
    setPending(scope);
    try {
      const snapshot = await request(controller.signal, true);
      if (!controller.signal.aborted) {
        const latest = snapshot.compactions.reduce<ContextCompaction | undefined>((a, b) => !a || b.at > a.at ? b : a, undefined);
        if (latest) setSummarized({ scope, id: latest.id });
        // A concurrent turn or checkpoint also changed the context while the POST was in flight.
        if (reads.current !== priorRead) setRetry(n => n + 1);
        else setResult({ scope, snapshot });
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        const info = errorInfo(error);
        if (info.status === 401 || info.status === 403 || info.status === 404) {
          reads.current?.abort();
          setResult({ scope, loadError: info });
        } else setResult(prev => ({ ...prev, scope, actionError: info }));
        return false;
      }
    } finally {
      if (write.current === controller) {
        write.current = null;
        setPending(undefined);
      }
    }
    return true;
  };
  return {
    ...current, loading: !!chatId && !current, compact, refresh: () => setRetry(n => n + 1),
    // The summary this session produced: the user's own request, or the running turn's.
    summarized: summarized?.scope === scope ? { id: summarized.id, manual: true } : progress?.refreshKey ? { id: progress.refreshKey, manual: false } : undefined,
    compacting: pending === scope || (turn?.status === 'running' && progress?.compacting === true),
  };
}
