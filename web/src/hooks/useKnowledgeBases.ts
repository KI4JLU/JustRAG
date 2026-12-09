import { useState, useCallback, useEffect, useRef, type Dispatch, type SetStateAction } from 'react';
import axios from 'axios';
import type { KnowledgeBase } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { useKbRemoval } from './useKbRemoval';
import { userErrorMessage } from '../utils/userErrors';
import type { AppNavigate } from '../routing/navigation';

/* `GET /api/kb` is paged (API.md: `?limit=` default 50, clamped to 100, and
 * `?offset=`). The overview needs EVERY row, not the first page: the
 * „Favoriten" and category chips filter client-side off this one list
 * (useTopicFilters), so a starred topic on page two would silently be missing
 * from its chip. Hence: walk the pages at the maximum size until one comes back
 * short.
 *
 * Two guards against a server that does not page the way API.md says: a page
 * that adds no new id ends the walk (an ignored offset would otherwise repeat
 * page one forever), and KB_LIST_MAX_PAGES caps it outright. Rows are de-duped
 * by id, because the list is ordered by created_at alone and a KB created
 * between two page requests shifts the window by one. */
export const KB_LIST_PAGE_SIZE = 100;
const KB_LIST_MAX_PAGES = 100;

export async function fetchAllPrivateKbs(): Promise<KnowledgeBase[]> {
  const rows: KnowledgeBase[] = [];
  const seen = new Set<string>();
  for (let page = 0; page < KB_LIST_MAX_PAGES; page++) {
    const res = await axios.get(`${API_BASE_URL}/api/kb`, {
      params: { limit: KB_LIST_PAGE_SIZE, offset: page * KB_LIST_PAGE_SIZE },
    });
    const batch: KnowledgeBase[] = Array.isArray(res.data) ? res.data : (res.data?.items || []);
    let added = 0;
    for (const kb of batch) {
      if (seen.has(kb.id)) continue;
      seen.add(kb.id);
      rows.push(kb);
      added++;
    }
    if (batch.length < KB_LIST_PAGE_SIZE || added === 0) break;
  }
  return rows;
}

interface UseKnowledgeBasesParams {
  onKBSelected: () => void;
  onTopicChatsRemoved: (kbId: string) => void;
  handleGoHome: () => void;
  // React state setter (functional form needed by handleRenameKB).
  setCurrentKb: Dispatch<SetStateAction<KnowledgeBase | null>>;
  setIsPro: (isPro: boolean) => void;
  /** Router navigation by view (routing/navigation.ts). */
  navigateTo: AppNavigate;
}

export function useKnowledgeBases({
  onKBSelected, onTopicChatsRemoved, handleGoHome,
  setCurrentKb, setIsPro, navigateTo,
}: UseKnowledgeBasesParams) {
  const { t } = useTheme();
  const { showConfirm, showPrompt } = useModalContext();
  const toast = useToast();
  const { removeKb, removing: removingKb } = useKbRemoval();
  const [kbs, setKbs] = useState<KnowledgeBase[]>([]);
  const [globalKbs, setGlobalKbs] = useState<KnowledgeBase[]>([]);
  // Until the first list arrived an empty list means nothing; `failed` is a
  // first fetch that did not arrive, and a retry returns it to `loading`.
  const [kbsStatus, setKbsStatus] = useState<'loading' | 'loaded' | 'failed'>('loading');

  const fetchKBs = useCallback(async (opts?: { silent?: boolean }) => {
    setKbsStatus(prev => (prev === 'failed' ? 'loading' : prev));
    try {
      // GET /api/kb/global is not paged (API.md); only the private list is.
      const [privateKbs, globalRes] = await Promise.all([
        fetchAllPrivateKbs(),
        axios.get(`${API_BASE_URL}/api/kb/global`),
      ]);
      setKbs(privateKbs);
      setGlobalKbs(Array.isArray(globalRes.data) ? globalRes.data : []);
      setKbsStatus('loaded');
    } catch (err: unknown) {
      console.error('Failed to fetch KBs:', err);
      // A list already on screen stays; only a first fetch can fail the page.
      setKbsStatus(prev => (prev === 'loaded' ? prev : 'failed'));
      // Suppress the error toast for background polling so a transient network
      // blip while files are processing doesn't spam the user.
      if (!opts?.silent) toast.error(userErrorMessage(err, t, { fallbackKey: 'kbFetchError' }));
    }
  }, [t, toast]);

  // Live processing count: while any KB still has files being ingested
  // (status pending/processing), poll the KB lists so the per-card
  // "processing" chip updates without a manual refresh. Polling stops on its
  // own once nothing is processing, so there is no idle traffic.
  const anyProcessing = [...kbs, ...globalKbs].some(
    (kb) => (kb.processingFileCount ?? 0) > 0,
  );
  useEffect(() => {
    if (!anyProcessing) return;
    const id = setInterval(() => { void fetchKBs({ silent: true }); }, 4000);
    return () => clearInterval(id);
  }, [anyProcessing, fetchKBs]);

  /* Makes `kb` the open topic: the state half of opening one, without the
   * navigation. Two callers: handleSelectKB below (a click — state, then the
   * URL), and the authenticated app when the URL names a topic that is not the
   * open one (a deep link, a reload, back/forward — the URL is already there). */
  const applyKbSelection = useCallback((kb: KnowledgeBase) => {
    setCurrentKb(kb);
    setIsPro(kb.isPro);
    onKBSelected();
  }, [onKBSelected, setCurrentKb, setIsPro]);

  // A stale overview/list response cannot reinstate access after a denial.
  const deniedKbIds = useRef(new Set<string>());
  const isKbDenied = useCallback((id: string) => deniedKbIds.current.has(id), []);
  const handleSelectKB = useCallback((kb: KnowledgeBase) => {
    if (isKbDenied(kb.id)) {
      navigateTo({ view: 'kb', kbId: kb.id });
      return;
    }
    applyKbSelection(kb);
    navigateTo({ view: 'kb', kbId: kb.id });
  }, [applyKbSelection, navigateTo, isKbDenied]);

  // Opens a KB known only by id. The discovery panel's rows are a thin
  // catalog projection (id/name/description/subscribed), while handleSelectKB
  // needs the full row — and an unsubscribed public KB is absent from
  // globalKbs by design, so it cannot be looked up locally either. Hence the
  // round trip to GET /api/kb/{id}, which is view-gated server-side.
  //
  // Resolves to whether the KB was opened (card KI-837): the global search
  // opens a source or a chat INSIDE the topic, and must not do so when the
  // topic could not be opened — the error has already been toasted here.
  // Resolves to the opened KB (its caller-aware row, capabilities included),
  // or null when it could not be opened.
  const fetchAccessibleKb = useCallback(async (id: string): Promise<KnowledgeBase | null> => {
    try {
      const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${encodeURIComponent(id)}`);
      deniedKbIds.current.delete(id);
      return res.data;
    } catch (err: unknown) {
      if (axios.isAxiosError(err) && (err.response?.status === 403 || err.response?.status === 404)) {
        deniedKbIds.current.add(id);
        // Invalidate the cached topic even if the route that asked has gone.
        setCurrentKb(current => current?.id === id ? null : current);
      }
      console.error('Failed to open KB:', err);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'kbFetchError' }));
      return null;
    }
  }, [setCurrentKb, toast, t]);

  // `isCurrent` lets a caller that opens the topic for a later step (a search
  // hit) drop a late response: when the user has picked something else since,
  // the topic is neither selected nor navigated to, and this resolves null.
  const handleOpenKbById = useCallback(async (id: string, isCurrent?: () => boolean) => {
    const kb = await fetchAccessibleKb(id);
    if (!kb) return null;
    if (isCurrent && !isCurrent()) return null;
    handleSelectKB(kb);
    return kb;
  }, [fetchAccessibleKb, handleSelectKB]);

  /* The full row of the topic a URL names. A loaded list row is used as is —
   * the cards open topics from the same rows — so the common back/forward
   * between topics costs no request. Otherwise (a deep link before the lists
   * arrived, an unsubscribed public topic, a topic shared since) it is
   * GET /api/kb/{id}, view-gated server-side. Resolves null when the topic
   * cannot be opened; the error has been toasted, the caller leaves the URL. */
  const resolveKbForRoute = useCallback(async (id: string, verifyAccess = false): Promise<KnowledgeBase | null> => {
    if (verifyAccess || isKbDenied(id)) return fetchAccessibleKb(id);
    const known = kbs.find(k => k.id === id) ?? globalKbs.find(k => k.id === id);
    return known ?? fetchAccessibleKb(id);
  }, [kbs, globalKbs, fetchAccessibleKb, isKbDenied]);

  const handleCreateKB = async () => {
    const name = await showPrompt(t('enterKBName'), '', t('newTopic'));
    if (!name) return;
    try {
      const res = await axios.post(`${API_BASE_URL}/api/kb`, { name });
      setKbs(prev => [res.data, ...prev]);
      handleSelectKB(res.data);
    } catch (err: unknown) {
      console.error('Failed to create KB:', err);
      toast.error(t('kbCreateError'));
    }
  };

  // Rename via the same prompt dialog KB creation uses, prefilled with the
  // current name. Owner-only on private KBs, system-admin-only on public ones
  // — canRenameKb decides whether a trigger is shown, the server (kbaccess.
  // CanRename on PATCH /api/kb/{id}) enforces it.
  //
  // Only the NAME is merged into local state. PATCH now answers with the full
  // caller-aware row (see saveKbSettings below), so replacing would be safe
  // too; the name-only merge predates that and is kept because a rename needs
  // nothing else from the response, and it does not depend on its shape.
  // currentKb is touched only if it IS the renamed KB (functional setter — a
  // rename from the Home card of a KB that is not open must not hijack the
  // open one).
  const handleRenameKB = useCallback(async (kb: KnowledgeBase, e?: React.MouseEvent) => {
    e?.stopPropagation();
    const answer = await showPrompt(t('renameKbPrompt'), kb.name, t('renameKb'));
    const name = (answer ?? '').trim();
    if (!name || name === kb.name) return;
    if (name.length > 255) {
      toast.error(t('kbNameTooLong'));
      return;
    }
    try {
      const res = await axios.patch(`${API_BASE_URL}/api/kb/${kb.id}`, { name });
      const newName: string = res.data?.name ?? name;
      const rename = (k: KnowledgeBase) => (k.id === kb.id ? { ...k, name: newName } : k);
      setKbs(prev => prev.map(rename));
      setGlobalKbs(prev => prev.map(rename));
      setCurrentKb(prev => (prev ? rename(prev) : prev));
    } catch (err: unknown) {
      console.error('Failed to rename KB:', err);
      toast.error(t('kbRenameError'));
    }
  }, [showPrompt, t, toast, setCurrentKb]);

  /* The KB settings panel's save. PATCH /api/kb/{id} answers with the KB in
   * the caller-aware shape of GET /api/kb/{id} (API.md): card fields, myRole,
   * memberCount and the caller's isFavorite/userCategoryIds — the store
   * re-reads it with the same column set as the list query. So the response
   * REPLACES the row: the star, the counts and the owned/shared split all
   * survive a save. It is replaced wherever the row lives — `kbs` for a
   * private topic, `globalKbs` for a public one — and in currentKb only if
   * that is this KB. Rejects on failure; the caller confirms and toasts. */
  const saveKbSettings = useCallback(async (kbId: string, data: Record<string, unknown>): Promise<KnowledgeBase> => {
    const res = await axios.patch<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`, data);
    const row = res.data;
    const replace = (list: KnowledgeBase[]) => list.map(k => (k.id === row.id ? row : k));
    setKbs(replace);
    setGlobalKbs(replace);
    setCurrentKb(prev => (prev && prev.id === row.id ? row : prev));
    return row;
  }, [setCurrentKb]);

  // Re-read one KB after its settings changed elsewhere (the admin console):
  // the lists and, when it is the open one, the open topic follow.
  const refreshKb = useCallback(async (kbId: string) => {
    try {
      const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`);
      const row = res.data;
      const replace = (list: KnowledgeBase[]) => list.map(k => (k.id === row.id ? row : k));
      setKbs(replace);
      setGlobalKbs(replace);
      // Only a real change replaces the open topic: a new object re-runs its
      // file fetch (useKbLifecycle), which would reselect excluded sources.
      setCurrentKb(prev => {
        if (!prev || prev.id !== row.id) return prev;
        const next = { ...prev, ...row };
        return JSON.stringify(next) === JSON.stringify(prev) ? prev : next;
      });
    } catch (err: unknown) {
      console.error('Failed to re-read KB:', err);
    }
  }, [setCurrentKb]);

  // Thin caller: removeKb (useKbRemoval) owns the delete-vs-leave decision,
  // the confirmation dialog(s), and the request. This only reacts to the
  // outcome — updating the local list and navigating home on success,
  // rolling nothing back (nothing was mutated yet) and toasting on failure.
  const handleDeleteKB = useCallback(async (kb: KnowledgeBase, e: React.MouseEvent) => {
    e.stopPropagation();
    let outcome: Awaited<ReturnType<typeof removeKb>>;
    try {
      outcome = await removeKb(kb);
    } catch (err: unknown) {
      console.error('Failed to remove KB:', err);
      toast.error(t('deleteKBError'));
      return;
    }
    if (outcome === 'cancelled') return;
    if (outcome === 'deleted' || outcome === 'left') onTopicChatsRemoved(kb.id);
    // Splice locally first, from whichever list actually holds it — a
    // subscribed public KB lives in globalKbs, not kbs, so both are
    // filtered. This guarantees the card disappears even if the reconciling
    // fetchKBs() below fails: fetchKBs swallows its own errors (logs +
    // toasts, never rethrows), so without this the just-deleted/left/
    // unsubscribed KB would silently stay on screen after a successful
    // request whose refetch happened to fail.
    setKbs(prev => prev.filter(k => k.id !== kb.id));
    setGlobalKbs(prev => prev.filter(k => k.id !== kb.id));
    // Navigate before the refetch, not after. If the caller was viewing the KB
    // they just removed, awaiting first would park them on a view whose KB no
    // longer exists for the whole round trip — and fetchKBs never rejects (it
    // swallows into console.error + a toast), so a hanging network would strand
    // them there indefinitely. The splice above already happened, so leaving is
    // safe immediately.
    handleGoHome();
    // Then still reconcile with the server — an unsubscribe (or auto_subscribe)
    // can change what the public list returns in ways local state can't
    // infer; same reload path KbCatalogPanel's onSubscriptionChange already
    // uses (Task 9). A failed refetch here degrades to "correct but slightly
    // stale" rather than the KB reappearing or staying stuck.
    await fetchKBs();
  }, [removeKb, onTopicChatsRemoved, handleGoHome, toast, t, fetchKBs]);

  /* `handleCreateGlobalKB` stood here and is deleted (developer ruling,
     18.09.2026): a topic is not CREATED global, it is created private and
     promoted. It POSTed /api/admin/global-kbs, which the „Globale KB erstellen"
     tile on „Geteiltes Wissen" was the only caller of. Promotion is the admin
     KB overview's publish action (POST /api/admin/kb/{id}/publish, gated on
     admin|superadmin in `KBOverviewDashboard`). The backend endpoint is
     untouched — this removes the app's path to it, not the route. */

  /* The star on a topic card (migration 0077).
   *
   * OPTIMISTIC, and it reverts. The row existence IS the flag server-side, so
   * there is nothing to reconcile beyond a boolean — and a star that waited for
   * a round trip would feel broken on a list the user is scanning. On failure
   * the previous value goes back and the toast says so, rather than leaving the
   * UI claiming something the server refused.
   *
   * Both lists are patched: a public topic lives in `globalKbs` and a private
   * one in `kbs`, and the card does not know which list it came from. */
  // `e` is absent when a drag into or out of the favorites flips the flag.
  const handleToggleFavorite = useCallback(async (kb: KnowledgeBase, e?: React.MouseEvent) => {
    e?.stopPropagation();
    const next = !kb.isFavorite;
    const patch = (list: KnowledgeBase[]) =>
      list.map(row => (row.id === kb.id ? { ...row, isFavorite: next } : row));
    setKbs(patch);
    setGlobalKbs(patch);
    try {
      const url = `${API_BASE_URL}/api/kb/${kb.id}/favorite`;
      if (next) await axios.put(url);
      else await axios.delete(url);
    } catch {
      const revert = (list: KnowledgeBase[]) =>
        list.map(row => (row.id === kb.id ? { ...row, isFavorite: !next } : row));
      setKbs(revert);
      setGlobalKbs(revert);
      toast.error(t('favoriteError'));
    }
  }, [toast, t]);

  const handleDeleteGlobalKB = useCallback(async (id: string, e: React.MouseEvent) => {
    e.stopPropagation();
    if (!await showConfirm(t('confirmDeleteGlobalKb'), undefined, { tone: 'destructive', confirmLabel: t('delete') })) return;
    let snapshot: KnowledgeBase[] = [];
    setGlobalKbs(prev => { snapshot = prev; return prev.filter(kb => kb.id !== id); });
    handleGoHome();
    try {
      await axios.delete(`${API_BASE_URL}/api/admin/global-kbs/${id}`);
      onTopicChatsRemoved(id);
    } catch {
      setGlobalKbs(snapshot);
      toast.error(t('deleteKBError'));
    }
  }, [showConfirm, t, handleGoHome, toast, onTopicChatsRemoved]);

  return {
    kbs, setKbs, globalKbs, setGlobalKbs, kbsStatus,
    fetchKBs, handleCreateKB, applyKbSelection, handleSelectKB, handleOpenKbById, resolveKbForRoute, isKbDenied, handleRenameKB, saveKbSettings, refreshKb, handleDeleteKB, removingKb,
    handleToggleFavorite, handleDeleteGlobalKB,
  };
}
