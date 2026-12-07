import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import { useChatTurns } from '../chatTurns/context';
import { API_BASE_URL } from '../api';
import type { ChatEntry, ChatListEntry, KnowledgeBase } from '../types';
import { nextChatRead } from '../utils/chatReadSequence';
import { compareHistory, isKeptChat, type HistoryFilters } from '../components/history/historyFilters';

const PAGE_SIZE = 20;
export type HistoryPageStatus = 'loading' | 'ready' | 'loading-more' | 'error' | 'more-error';

interface HistoryPage {
  chats: ChatListEntry[];
  kept?: ChatListEntry[];
  nextCursor: string | null;
}

interface LoadedHistory {
  rows: ChatListEntry[];
  revisions: ReadonlyMap<string, number>;
  firstRead: number;
  nextCursor: string | null;
  /** Last server row at the cursor. Local changes cannot move that boundary. */
  boundary?: ChatListEntry;
  pages: number;
}

type Patch = (loaded: LoadedHistory) => LoadedHistory;

// History owns placement. Other fields follow the more recent read, while
// confirmed activity can only advance, even when requests arrive out of order.
function reconcile(history: ChatListEntry, other: ChatListEntry, otherIsNewer: boolean) {
  if (!other.userId) return history;
  const fields = otherIsNewer || !history.userId ? {
    ...other, pinnedAt: history.pinnedAt, pinPosition: history.pinPosition, sectionId: history.sectionId,
  } : history;
  const activity = history.userId && compareHistory(history, other, 'activity') <= 0 ? history : other;
  return fields.updatedAt === activity.updatedAt ? fields : { ...fields, updatedAt: activity.updatedAt };
}

const EMPTY: LoadedHistory = { rows: [], revisions: new Map(), firstRead: 0, nextCursor: null, pages: 0 };

async function fetchPages(params: Record<string, string | number>, signal: AbortSignal, cursor: string | null, depth: number) {
  // Explicit reconciliation (e.g. a refused pin order) preserves the loaded depth.
  let nextCursor = cursor;
  let boundary: ChatListEntry | undefined;
  let pages = 0;
  const observations: { chat: ChatListEntry; revision: number }[] = [];
  const firstRead = nextChatRead();
  do {
    const revision = pages === 0 ? firstRead : nextChatRead();
    const { data } = await axios.get<HistoryPage>(`${API_BASE_URL}/api/chats`, {
      params: nextCursor ? { ...params, cursor: nextCursor } : params, signal,
    });
    signal.throwIfAborted();
    for (const chat of [...(data.kept ?? []), ...data.chats]) {
      observations.push({ chat, revision });
    }
    boundary = data.chats.at(-1);
    nextCursor = data.nextCursor;
    pages++;
  } while (nextCursor && pages < depth);
  return { observations, firstRead, nextCursor, boundary, pages };
}

// Topic history owns placement for chats with a KB. Discovery supplies the
// agent name, and its own history also includes conversations without a KB.
async function fetchAgentRows(agentId: string, signal: AbortSignal) {
  const revision = nextChatRead();
  const { data } = await axios.get<ChatEntry[]>(`${API_BASE_URL}/api/agents/${encodeURIComponent(agentId)}/chats`, { signal });
  return data.filter(chat => chat.agentId === agentId).map(chat => ({ chat, revision }));
}

export function useHistoryPages(
  kbId: string | null | undefined, section: HistoryFilters['section'], since: number | null,
  sort: HistoryFilters['sortBy'], membershipKey: string, agent?: { id: string; name: string } | null, topics?: ReadonlyMap<string, KnowledgeBase>,
) {
  const turns = useChatTurns();
  const topicLookup = useRef(topics);
  useEffect(() => { topicLookup.current = topics; }, [topics]);
  const params = useMemo(() => ({
    limit: PAGE_SIZE, sort,
    ...(kbId && { kbId }),
    ...(section !== 'all' && { section }),
    ...(since !== null && { since: new Date(since).toISOString() }),
  }), [kbId, section, since, sort]);

  const [loaded, setLoaded] = useState(EMPTY);
  const [status, setStatus] = useState<HistoryPageStatus>('loading');
  // Writes that settle during this read also apply to its eventual response.
  const request = useRef<{ controller: AbortController; patches: Patch[]; refreshPending: boolean; background: boolean; morePending: boolean } | null>(null);
  const agentRead = useRef<AbortController | null>(null);
  const [resumeMore, setResumeMore] = useState(0);
  const readVersion = useRef(0);
  const extendOnRetry = useRef(true);
  const read = useCallback(function readPages(cursor: string | null, depth = 1, extend = true, loadedDepth = 0, background = false, morePending = false): Promise<void> {
    request.current?.controller.abort();
    readVersion.current++;
    const patches: Patch[] = [];
    const controller = new AbortController();
    const active = { controller, patches, refreshPending: false, background, morePending };
    request.current = active;
    let settledDepth = loadedDepth;
    if (!cursor) {
      agentRead.current?.abort();
      agentRead.current = controller;
    }
    const agentRows = agent && !cursor ? fetchAgentRows(agent.id, controller.signal).catch(() => []) : null;
    return fetchPages(params, controller.signal, cursor, depth).then(page => {
      if (controller.signal.aborted) return;
      settledDepth = (cursor ? loadedDepth : 0) + (extend ? page.pages : 0);
      for (const { chat, revision } of page.observations) turns?.observeRows([chat], revision);
      setLoaded(prev => {
        const previous = new Map(prev.rows.map(row => [row.id, row]));
        const rows = cursor ? new Map(previous) : new Map<string, ChatListEntry>();
        const revisions = new Map(cursor ? prev.revisions : []);
        for (const { chat, revision } of page.observations) {
          const prior = rows.get(chat.id) ?? previous.get(chat.id);
          const priorRevision = revisions.get(chat.id) ?? prev.revisions.get(chat.id) ?? 0;
          rows.set(chat.id, prior ? reconcile(chat, prior, priorRevision > revision) : chat);
          revisions.set(chat.id, Math.max(revision, priorRevision));
        }
        const loaded = {
          rows: [...rows.values()], revisions, firstRead: cursor ? prev.firstRead : page.firstRead,
          nextCursor: page.nextCursor, boundary: page.boundary, pages: (cursor ? prev.pages : 0) + (extend ? page.pages : 0),
        };
        return patches.reduce<LoadedHistory>((current, patch) => patch(current), loaded);
      });
      setStatus('ready');
      if (agentRows && agent) void agentRows.then(observations => {
        if (controller.signal.aborted || !observations.length) return;
        const extras = observations.map(({ chat, revision }) => {
          const kb = topicLookup.current?.get(chat.kbId);
          const row: ChatListEntry = { ...chat, kbName: kb?.name ?? agent.name,
            kbVisibility: kb?.isGlobal || kb?.visibility === 'public' ? 'public' : 'private',
            kbRole: kb?.myRole ?? 'view' };
          turns?.observeRows([row], revision);
          return { row, revision };
        });
        setLoaded(prev => {
          // A topic page has authoritative names, placement and permissions.
          const revisions = new Map(prev.revisions);
          const rows = [...prev.rows];
          for (const { row, revision } of extras) {
            if (revisions.has(row.id)) continue;
            revisions.set(row.id, revision);
            rows.push(row);
          }
          return { ...prev, rows, revisions };
        });
      });
    }, () => {
      // The loaded list stands when a refresh nobody asked for fails.
      if (!controller.signal.aborted && !background) {
        extendOnRetry.current = extend;
        setStatus(cursor ? 'more-error' : 'error');
      }
    }).finally(() => {
      if (request.current !== active) return;
      request.current = null;
      if (controller.signal.aborted) return;
      if (active.refreshPending) void readPages(null, settledDepth, true, settledDepth, true, active.morePending);
      else if (active.morePending) setResumeMore(n => n + 1);
    });
  }, [params, turns, agent]);

  const [source, setSource] = useState({ params, membershipKey });
  if (source.params !== params || source.membershipKey !== membershipKey) {
    setSource({ params, membershipKey });
    setStatus('loading');
    // Kept chats are unfiltered, including across subscription changes.
    const kept = loaded.rows.filter(isKeptChat);
    setLoaded({ ...EMPTY, rows: kept, revisions: new Map(kept.map(c => [c.id, loaded.revisions.get(c.id) ?? 0])) });
  }
  useEffect(() => {
    void read(null);
    return () => { agentRead.current?.abort(); request.current?.controller.abort(); request.current = null; };
  }, [read, membershipKey]);

  const refresh = useCallback(() => {
    setStatus('loading');
    return read(null, loaded.pages, true, loaded.pages);
  }, [read, loaded.pages]);
  const refreshHistoryWhenIdle = useCallback(() => {
    if (request.current) request.current.refreshPending = true;
    else void read(null, loaded.pages, true, loaded.pages, true);
  }, [read, loaded.pages]);
  useEffect(() => turns?.subscribeHistory(refreshHistoryWhenIdle), [turns, refreshHistoryWhenIdle]);

  const loadMore = useCallback(() => {
    if (request.current) {
      // The scroll sentinel asks once; the status shows no read in progress here.
      if (request.current.background) request.current.morePending = true;
      return;
    }
    if (loaded.nextCursor) {
      setStatus('loading-more');
      void read(loaded.nextCursor, 1, status !== 'more-error' || extendOnRetry.current, loaded.pages);
    } else {
      // A local insertion can spill onto another page even at the server's end.
      setLoaded(prev => ({ ...prev, pages: loaded.pages + 1 }));
    }
  }, [read, loaded.nextCursor, loaded.pages, status]);
  const resumeLoadMore = useEffectEvent(() => loadMore());
  useEffect(() => {
    if (resumeMore) resumeLoadMore();
  }, [resumeMore]);
  const updateRows = useCallback((update: (rows: ChatListEntry[]) => ChatListEntry[]) => {
    setLoaded(prev => ({ ...prev, rows: update(prev.rows) }));
  }, []);

  const patchLoaded = useCallback((patch: Patch) => {
    request.current?.patches.push(patch);
    setLoaded(patch);
  }, []);

  const patchRows = useCallback((patch: (rows: ChatListEntry[]) => ChatListEntry[]) => {
    const revision = nextChatRead();
    patchLoaded(prev => {
      const rows = patch(prev.rows);
      const unchanged = new Set(prev.rows);
      const revisions = new Map(rows.map(row => [row.id, unchanged.has(row) ? prev.revisions.get(row.id) ?? 0 : revision]));
      return { ...prev, rows, revisions };
    });
  }, [patchLoaded]);

  const observeTopic = useCallback((topic: ChatListEntry[], revision: number, matches: (row: ChatListEntry) => boolean) => {
    if (!topic.length) return;
    patchLoaded(prev => {
      const rows = new Map(prev.rows.map(row => [row.id, row]));
      const revisions = new Map(prev.revisions);
      let changed = false;
      for (const row of topic) {
        if (!row.userId) continue;
        const prior = rows.get(row.id);
        const priorRevision = revisions.get(row.id) ?? 0;
        if (prior) {
          const next = reconcile(prior, row, revision > priorRevision);
          if (next === prior) continue;
          rows.set(row.id, next);
        } else {
          // A topic list can be much larger than the loaded pages. Only a
          // fresh observation inside this query's server boundary belongs here.
          if (!prev.pages || revision <= prev.firstRead || !matches(row)
            || (prev.nextCursor && prev.boundary && compareHistory(row, prev.boundary, sort) > 0)) continue;
          rows.set(row.id, { ...row, pinnedAt: null, pinPosition: null, sectionId: null });
        }
        revisions.set(row.id, Math.max(revision, priorRevision));
        changed = true;
      }
      return changed ? { ...prev, rows: [...rows.values()], revisions } : prev;
    });
  }, [patchLoaded, sort]);
  const refill = useCallback(() => {
    if (!request.current && loaded.nextCursor) {
      setStatus('loading-more');
      void read(loaded.nextCursor, 1, false, loaded.pages);
    }
  }, [read, loaded.nextCursor, loaded.pages]);

  const latestRefresh = useRef<typeof refresh | null>(refresh);
  useEffect(() => {
    latestRefresh.current = refresh;
    return () => { latestRefresh.current = null; };
  }, [refresh]);
  // A read that overlaps a write can carry the old pin/order. Reconcile
  // against the current query, even if the user changed filters meanwhile.
  const pendingWrites = useRef(0);
  const needsRefresh = useRef(false);
  const beginWrite = useCallback(() => {
    agentRead.current?.abort();
    const interrupted = request.current;
    interrupted?.controller.abort();
    pendingWrites.current++;
    needsRefresh.current ||= !!interrupted || pendingWrites.current > 1;
    const started = readVersion.current;
    return (force = false) => {
      needsRefresh.current ||= force || started !== readVersion.current;
      if (--pendingWrites.current === 0 && needsRefresh.current) {
        needsRefresh.current = false;
        void latestRefresh.current?.();
      }
    };
  }, []);
  return {
    ...loaded, capacity: Math.max(1, loaded.pages) * PAGE_SIZE,
    status, refresh, loadMore, refill, updateRows, patchRows, observeTopic, beginWrite,
  };
}
