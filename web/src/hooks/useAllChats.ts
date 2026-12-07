import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';
import { nextChatRead } from '../utils/chatReadSequence';
import type { ChatEntry, ChatListEntry, ChatSection, KnowledgeBase } from '../types';
import { activitySince, compareHistory, filterHistory, isKeptChat, matchesHistory, type HistoryFilterContext, type HistoryFilters } from '../components/history/historyFilters';
import { useHistoryPages } from './useHistoryPages';

interface UseAllChatsParams extends Pick<HistoryFilterContext, 'sectionOf' | 'openTopicId'> {
  agent?: { id: string; name: string } | null;
  topics?: ReadonlyMap<string, KnowledgeBase>;
  filters: HistoryFilters;
  /** The open topic's confirmed chat list and the sequence of its GET. */
  liveChats: ChatEntry[];
  topicRevision: number;
  /** Called when a pin or unpin was refused; the lists are back as they were. */
  onPinError: (pinned: boolean) => void;
  /** Called when the order of the pinned chats could not be saved. */
  onPinOrderError: () => void;
  /** Called when a section could not be created, renamed or deleted. */
  onSectionError: (action: 'create' | 'rename' | 'delete') => void;
  /** The topic `liveChats` belongs to once they are loaded. */
  currentKb: KnowledgeBase | null;
  /** Sorted ids of subscribed public topics. Only section queries depend on them. */
  subscribedKey: string;
}

function useActivitySince(activity: HistoryFilters['activity']) {
  const [, tick] = useState(0);
  useEffect(() => {
    if (activity === 'all') return;
    let timer: ReturnType<typeof setTimeout>;
    function schedule() {
      clearTimeout(timer);
      const now = new Date();
      const midnight = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
      timer = setTimeout(update, midnight.getTime() - now.getTime());
    }
    function update() {
      tick(day => day + 1);
      schedule();
    }
    const onVisibility = () => { if (document.visibilityState === 'visible') update(); };
    schedule();
    document.addEventListener('visibilitychange', onVisibility);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', onVisibility); };
  }, [activity]);
  return activitySince(activity);
}

/** Merge the paged history and the current topic by id. Absence from a topic
 * snapshot is not a deletion. Only an explicit delete hides a fetched row. */
export function useAllChats({
  agent, topics, liveChats, topicRevision, onPinError, onPinOrderError, onSectionError, currentKb, subscribedKey, filters, openTopicId, sectionOf,
}: UseAllChatsParams) {
  const since = useActivitySince(filters.activity);
  const { rows: fetched, status, nextCursor, capacity, boundary, pages, refresh: load, loadMore, refill, beginWrite, updateRows: setFetched, patchRows, observeTopic } =
    useHistoryPages(filters.topic === 'open' ? openTopicId : undefined, filters.section, since, filters.sortBy,
      filters.section === 'all' ? '' : subscribedKey, agent, topics);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(() => new Set());
  const [titles, setTitles] = useState<ReadonlyMap<string, string>>(() => new Map());
  // A topic list read before a leave/delete can still arrive afterwards.
  const [removedAt, setRemovedAt] = useState<ReadonlyMap<string, number>>(() => new Map());
  const topicRows = useMemo<ChatListEntry[]>(() => {
    if (!currentKb || topicRevision <= (removedAt.get(currentKb.id) ?? -1)) return [];
    return liveChats.filter(c => c.kbId === currentKb.id).map(chat => ({
      ...chat, kbName: currentKb.name, kbRole: currentKb.myRole ?? 'view',
      kbVisibility: currentKb.visibility === 'public' || currentKb.isGlobal ? 'public' : 'private',
    }));
  }, [liveChats, currentKb, topicRevision, removedAt]);

  const recordTopic = useEffectEvent(() => {
    observeTopic(topicRows, topicRevision, row => matchesHistory(row, filters, { openTopicId, sectionOf }, since));
  });
  useEffect(() => {
    recordTopic();
  }, [topicRows, topicRevision, pages, boundary, since, subscribedKey, openTopicId, filters.section, filters.topic, filters.sortBy]);

  const merged = useMemo(() => {
    const byId = new Map(fetched.map(c => [c.id, c]));
    // Until a read confirms a row in the loaded range, it can still be
    // displayed from the open topic. The full history owns pin placement.
    for (const row of topicRows) {
      if (!byId.has(row.id)) byId.set(row.id, pages ? { ...row, pinnedAt: null, pinPosition: null, sectionId: null } : row);
    }
    for (const id of hidden) byId.delete(id);
    for (const [id, title] of titles) {
      const row = byId.get(id);
      if (row) byId.set(id, { ...row, title });
    }
    const rows: ChatListEntry[] = [];
    for (const row of byId.values()) {
      if (row.type !== 'agent') rows.push(row);
      else if (agent && row.agentId === agent.id) rows.push({ ...row, agentName: agent.name });
    }
    return rows;
  }, [agent, fetched, topicRows, pages, hidden, titles]);

  const { chats, overflow, plainCount } = useMemo(() => {
    const kept = merged.filter(isKeptChat);
    const candidates = merged.filter(c =>
      !isKeptChat(c) && (!nextCursor || !boundary || compareHistory(c, boundary, filters.sortBy) <= 0),
    );
    const plain = filterHistory(candidates, filters, { openTopicId, sectionOf }, since);
    return { chats: [...kept, ...plain.slice(0, capacity)], overflow: plain.length > capacity, plainCount: plain.length };
  }, [merged, nextCursor, boundary, filters, openTopicId, sectionOf, since, capacity]);
  const hasMore = (filters.topic !== 'open' || openTopicId !== null) && (!!nextCursor || overflow);

  // Includes newly created chats which so far exist only in the live list.
  const fetchedRef = useRef(chats);
  useEffect(() => { fetchedRef.current = chats; }, [chats]);

  // The first stream frame and a successful branch create a row before a
  // history GET sees it. A stream insert uses the client clock until the
  // subsequent topic GET supplies the stored title and timestamps.
  const insertChat = useCallback((chat: ChatListEntry) => {
    patchRows(rows => rows.some(c => c.id === chat.id) ? rows : [...rows, chat]);
  }, [patchRows]);
  const pendingTitle = useCallback((id: string, title: string) => {
    setTitles(prev => new Map(prev).set(id, title));
  }, []);
  const finishRename = useCallback((id: string, title: string | null) => {
    if (title !== null) patchRows(rows => rows.map(c => c.id === id ? { ...c, title } : c));
    setTitles(prev => {
      if (!prev.has(id)) return prev;
      const next = new Map(prev);
      next.delete(id);
      return next;
    });
  }, [patchRows]);
  const pendingDelete = useCallback((ids: string[]) => {
    setHidden(prev => new Set([...prev, ...ids]));
  }, []);
  const [refilling, setRefilling] = useState(false);
  const finishDelete = useCallback((requested: string[], deleted: string[]) => {
    const removed = new Set(deleted);
    setHidden(prev => {
      const next = new Set(prev);
      for (const id of requested) {
        if (removed.has(id)) next.add(id);
        else next.delete(id);
      }
      return next;
    });
    if (removed.size) {
      patchRows(rows => rows.filter(c => !removed.has(c.id)));
      setRefilling(true);
    }
  }, [patchRows]);
  const removeTopicChats = useCallback((kbId: string) => {
    const revision = nextChatRead();
    setRemovedAt(prev => new Map(prev).set(kbId, revision));
    patchRows(rows => rows.filter(row => row.kbId !== kbId));
    setRefilling(true);
  }, [patchRows]);
  const needsTail = refilling && hasMore && !!nextCursor && plainCount < capacity;
  if (refilling && !needsTail && status === 'ready') setRefilling(false);
  useEffect(() => {
    if (needsTail && status === 'ready') refill();
  }, [status, needsTail, refill]);

  /* Keep a chat at hand, or let it go (PUT / DELETE /api/chats/{id}/pin):
     pinned in „Angepinnt" (`sectionId` null) or filed in one of the user's
     sections. Both lists show it at once; a refused request puts them back
     and says so. */
  const setPinned = useCallback(async (id: string, pinned: boolean, sectionId: string | null = null) => {
    type Kept = Pick<ChatEntry, 'pinnedAt' | 'pinPosition' | 'sectionId'>;
    const write = (kept: Kept) => <T extends ChatEntry>(rows: T[]) =>
      rows.map(c => (c.id === id ? { ...c, ...kept } : c));
    const before = fetchedRef.current.find(c => c.id === id);
    const previous: Kept = {
      pinnedAt: before?.pinnedAt ?? null,
      pinPosition: before?.pinPosition ?? null,
      sectionId: before?.sectionId ?? null,
    };
    const next: Kept = pinned
      ? {
        pinnedAt: previous.pinnedAt ?? new Date().toISOString(),
        sectionId,
        // It keeps its place only while it stays in its section.
        pinPosition: isKeptChat(previous) && previous.sectionId === sectionId ? previous.pinPosition : null,
      }
      : { pinnedAt: null, pinPosition: null, sectionId: null };
    const settled = beginWrite();
    setFetched(rows => {
      const current = before && !rows.some(c => c.id === id) ? [...rows, before] : rows;
      return write(next)(current);
    });
    try {
      const url = `${API_BASE_URL}/api/chats/${id}/pin`;
      await (pinned ? axios.put(url, sectionId ? { sectionId } : {}) : axios.delete(url));
      // A chat the list does not hold yet could not be shown as kept: read it.
      settled(!before);
      return true;
    } catch {
      setFetched(write(previous));
      onPinError(pinned);
      settled();
      return false;
    }
  }, [onPinError, beginWrite, setFetched]);

  /* Save the user's order of one section's chats (PUT /api/chats/pin-order):
     `ids` front to back, all of them; `sectionId` null is „Angepinnt". Shown
     at once; when the save is refused the list is read again, which brings
     the stored order back. */
  const showOrder = useCallback((ids: string[], sectionId: string | null) => {
    const place = new Map(ids.map((id, i) => [id, i + 1]));
    const write = <T extends ChatEntry>(rows: T[]) =>
      rows.map(c => (isKeptChat(c) && (c.sectionId ?? null) === sectionId
        ? { ...c, pinPosition: place.get(c.id) ?? null }
        : c));
    setFetched(write);
  }, [setFetched]);
  const saveOrder = useCallback(async (ids: string[], sectionId: string | null) => {
    const settled = beginWrite();
    try {
      await axios.put(`${API_BASE_URL}/api/chats/pin-order`, sectionId ? { chatIds: ids, sectionId } : { chatIds: ids });
      settled();
    } catch {
      onPinOrderError();
      settled(true);
    }
  }, [onPinOrderError, beginWrite]);
  const setPinnedOrder = useCallback(async (ids: string[], sectionId: string | null = null) => {
    showOrder(ids, sectionId);
    await saveOrder(ids, sectionId);
  }, [showOrder, saveOrder]);

  /* File a chat at a place in a section (a row dropped there): pin it in
     `sectionId` and give the section the order `ids`, which holds the chat.
     Both show at once; the order is saved once the pin is — the server only
     orders chats that are in the section. */
  const fileAt = useCallback(async (id: string, sectionId: string | null, ids: string[]) => {
    const pinning = setPinned(id, true, sectionId);
    showOrder(ids, sectionId);
    if (await pinning) await saveOrder(ids, sectionId);
  }, [setPinned, showOrder, saveOrder]);

  /* The user's own sections (/api/chat-sections). A write resolves true when
     the server took it; a refusal is reported through `onSectionError`. */
  const [sections, setSections] = useState<ChatSection[]>([]);
  useEffect(() => {
    let cancelled = false;
    axios.get<ChatSection[]>(`${API_BASE_URL}/api/chat-sections`)
      .then((res) => { if (!cancelled) setSections(res.data); })
      // No sections then; pinned chats and the history still show.
      .catch((err: unknown) => { console.error('Failed to fetch the chat sections:', err); });
    return () => { cancelled = true; };
  }, []);

  const createSection = useCallback(async (name: string) => {
    try {
      const res = await axios.post<ChatSection>(`${API_BASE_URL}/api/chat-sections`, { name });
      setSections(prev => [...prev, res.data]);
      return res.data;
    } catch {
      onSectionError('create');
      return null;
    }
  }, [onSectionError]);

  const renameSection = useCallback(async (id: string, name: string) => {
    try {
      await axios.patch(`${API_BASE_URL}/api/chat-sections/${id}`, { name });
      setSections(prev => prev.map(s => (s.id === id ? { ...s, name } : s)));
      return true;
    } catch {
      onSectionError('rename');
      return false;
    }
  }, [onSectionError]);

  /* Save the user's order of their sections (PUT /api/chat-sections/order):
     all ids, front to back. Shown at once; when the save is refused the
     sections are read again, which brings the stored order back. */
  const setSectionOrder = useCallback(async (ids: string[]) => {
    const place = new Map(ids.map((id, i) => [id, i]));
    const at = (s: ChatSection) => place.get(s.id) ?? ids.length;
    // A stable sort: sections not named keep their order, after the others.
    setSections(prev => [...prev].sort((a, b) => at(a) - at(b)));
    try {
      await axios.put(`${API_BASE_URL}/api/chat-sections/order`, { sectionIds: ids });
    } catch {
      onPinOrderError();
      try {
        const res = await axios.get<ChatSection[]>(`${API_BASE_URL}/api/chat-sections`);
        setSections(res.data);
      } catch (err: unknown) {
        console.error('Failed to fetch the chat sections:', err);
      }
    }
  }, [onPinOrderError]);

  /* Deleting a section lets its chats go back to the plain history. */
  const deleteSection = useCallback(async (id: string) => {
    const settled = beginWrite();
    try {
      await axios.delete(`${API_BASE_URL}/api/chat-sections/${id}`);
    } catch {
      onSectionError('delete');
      settled();
      return false;
    }
    const release = <T extends ChatEntry>(rows: T[]) =>
      rows.map(c => (c.sectionId === id ? { ...c, pinnedAt: null, pinPosition: null, sectionId: null } : c));
    settled();
    setSections(prev => prev.filter(s => s.id !== id));
    setFetched(release);
    return true;
  }, [onSectionError, beginWrite, setFetched]);

  return {
    chats, status, hasMore, loadMore, refresh: load,
    insertChat, removeTopicChats, pendingTitle, finishRename, pendingDelete, finishDelete, setPinned, setPinnedOrder, fileAt,
    sections, createSection, renameSection, deleteSection, setSectionOrder,
  };
}
