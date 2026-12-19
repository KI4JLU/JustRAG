import { useCallback, useEffect, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../api';

/**
 * How a chat was left on screen, saved with the chat on the server
 * (`GET`/`PUT /api/chats/{id}/view-state`): its side panel and whether its
 * details card is open. Going back to a chat shows it as it was; a chat never
 * arranged starts closed.
 */
export interface ChatSidePanelState {
  open: boolean;
  maximized: boolean;
  /** The open tabs in strip order: the panel's fixed entries only (a cited source or an answer's file is not kept). */
  tabs: string[];
  active: string | null;
}

export interface ChatViewState {
  panel?: ChatSidePanelState;
  detailsOpen?: boolean;
}

const url = (chatId: string) => `${API_BASE_URL}/api/chats/${encodeURIComponent(chatId)}/view-state`;

/**
 * The open chat's view state: `state` is null until it is read (and for a new
 * chat, which has none yet); `save` writes the parts it is given. A failed read
 * or write leaves the chat as it is on screen — the arrangement is a comfort,
 * never in the way.
 */
export function useChatViewState(chatId: string | null) {
  const [loaded, setLoaded] = useState<{ chatId: string; state: ChatViewState } | null>(null);
  useEffect(() => {
    if (!chatId) return;
    const controller = new AbortController();
    axios.get<ChatViewState>(url(chatId), { signal: controller.signal })
      .then(res => setLoaded({ chatId, state: readViewState(res.data) }))
      .catch(() => { if (!controller.signal.aborted) setLoaded({ chatId, state: {} }); });
    return () => controller.abort();
  }, [chatId]);
  const save = useCallback((patch: ChatViewState) => {
    if (!chatId) return;
    setLoaded(prev => (prev?.chatId === chatId ? { chatId, state: { ...prev.state, ...patch } } : prev));
    void (async () => {
      try { await axios.put(url(chatId), patch); } catch { /* the arrangement stays as it is on screen */ }
    })();
  }, [chatId]);
  return { state: loaded?.chatId === chatId ? loaded.state : null, save };
}

/** A stored view state as the app can use it: a part that is malformed is dropped. */
export function readViewState(raw: unknown): ChatViewState {
  const out: ChatViewState = {};
  if (!raw || typeof raw !== 'object') return out;
  const { panel, detailsOpen } = raw as Record<string, unknown>;
  if (typeof detailsOpen === 'boolean') out.detailsOpen = detailsOpen;
  if (panel && typeof panel === 'object') {
    const p = panel as Record<string, unknown>;
    const tabs = Array.isArray(p.tabs) ? p.tabs.filter((tab): tab is string => typeof tab === 'string') : [];
    out.panel = {
      open: p.open === true,
      maximized: p.maximized === true,
      tabs,
      active: typeof p.active === 'string' ? p.active : null,
    };
  }
  return out;
}
