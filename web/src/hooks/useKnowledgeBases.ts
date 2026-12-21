import { useState, useCallback, useEffect, useRef, type Dispatch, type SetStateAction } from 'react';
import axios from 'axios';
import type { KbRole, KnowledgeBase } from '../types';
import { API_BASE_URL } from '../api';
import { useTheme } from '../contexts/ThemeContext';
import { useModalContext } from '../contexts/ModalContext';
import { useToast } from '../contexts/ToastContext';
import { useKbRemoval } from './useKbRemoval';
import { errorInfo, userErrorMessage } from '../utils/userErrors';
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

  const fetchGeneration = useRef(0);
  // Resolves true once this read reached the lists, false when it failed or a
  // later read replaced it.
  const fetchKBs = useCallback(async (opts?: { silent?: boolean }): Promise<boolean> => {
    const generation = ++fetchGeneration.current;
    setKbsStatus(prev => (prev === 'failed' ? 'loading' : prev));
    try {
      // GET /api/kb/global is not paged (API.md); only the private list is.
      const [privateKbs, globalRes] = await Promise.all([
        fetchAllPrivateKbs(),
        axios.get(`${API_BASE_URL}/api/kb/global`),
      ]);
      if (generation !== fetchGeneration.current) return false;
      setKbs(privateKbs);
      setGlobalKbs(Array.isArray(globalRes.data) ? globalRes.data : []);
      setKbsStatus('loaded');
      return true;
    } catch (err: unknown) {
      if (generation !== fetchGeneration.current) return false;
      console.error('Failed to fetch KBs:', err);
      // A list already on screen stays; only a first fetch can fail the page.
      setKbsStatus(prev => (prev === 'loaded' ? prev : 'failed'));
      // Suppress the error toast for background polling so a transient network
      // blip while files are processing doesn't spam the user.
      if (!opts?.silent) toast.error(userErrorMessage(err, t, { fallbackKey: 'kbFetchError' }));
      return false;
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
  // catalog projection (id/name/description/membership), while handleSelectKB
  // needs the full row — and an unjoined public KB is absent from
  // globalKbs by design, so it cannot be looked up locally either. Hence the
  // round trip to GET /api/kb/{id}, which is view-gated server-side.
  //
  // Resolves to whether the KB was opened (card KI-837): the global search
  // opens a source or a chat INSIDE the topic, and must not do so when the
  // topic could not be opened — the error has already been toasted here.
  // Resolves to the opened KB (its caller-aware row, capabilities included),
  // or null when it could not be opened.
  // When each topic was last read whole (GET /api/kb/{id}), for refreshKb's maxAgeMs.
  const kbReadAt = useRef(new Map<string, number>());
  const fetchAccessibleKb = useCallback(async (id: string): Promise<KnowledgeBase | null> => {
    try {
      const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${encodeURIComponent(id)}`);
      kbReadAt.current.set(id, Date.now());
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
   * arrived, an unjoined public topic, a topic shared since) it is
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
  // `maxAgeMs` skips a topic read whole within that time (opening it reads it).
  const refreshKb = useCallback(async (kbId: string, maxAgeMs = 0) => {
    const readAt = kbReadAt.current.get(kbId);
    if (maxAgeMs > 0 && readAt !== undefined && Date.now() - readAt < maxAgeMs) return;
    try {
      const res = await axios.get<KnowledgeBase>(`${API_BASE_URL}/api/kb/${kbId}`);
      kbReadAt.current.set(kbId, Date.now());
      const row = res.data;
      const replace = (list: KnowledgeBase[]) => list.map(k => (k.id === row.id ? row : k));
      setKbs(replace);
      setGlobalKbs(replace);
      // Only a real change replaces the open topic: a new object re-runs its
      // file fetch (useKbLifecycle), which would reselect excluded sources.
      setCurrentKb(prev => {
        if (!prev || prev.id !== row.id) return prev;
        // Fields the server omits when false or unset clear here too.
        const next = { ...prev, ...row, chatReadOnly: row.chatReadOnly, republishedAt: row.republishedAt, myRole: row.myRole };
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
      const deleting = kb.myRole === 'owner' && kb.visibility !== 'public' && !kb.isGlobal;
      // No membership to leave (left elsewhere, or never joined): say so and
      // reconcile the list instead of offering a retry that cannot succeed.
      if (!deleting && errorInfo(err).status === 404) {
        toast.error(t('leaveTopicNotMember'));
        await fetchKBs({ silent: true });
        return;
      }
      toast.error(userErrorMessage(err, t, { fallbackKey: deleting ? 'deleteKBError' : 'leaveTopicError' }));
      return;
    }
    if (outcome === 'cancelled') return;
    // Chats that are gone, or kept in a topic the caller can no longer open
    // (the history would not list them again), leave the cached history.
    if (outcome !== 'left') onTopicChatsRemoved(kb.id);
    // Drop the topic locally before reconciling, including a cached open row.
    setKbs(prev => prev.filter(k => k.id !== kb.id));
    setGlobalKbs(prev => prev.filter(k => k.id !== kb.id));
    setCurrentKb(prev => prev?.id === kb.id ? null : prev);
    handleGoHome();
    await fetchKBs();
  }, [removeKb, onTopicChatsRemoved, handleGoHome, toast, t, setCurrentKb, fetchKBs]);

  const joining = useRef(new Set<string>());
  const joinTopic = useCallback(async (id: string): Promise<KbRole | null> => {
    if (joining.current.has(id)) return null;
    joining.current.add(id);
    try {
      // role is the effective role: a system admin's or superadmin's join
      // writes the same view row as anyone's, and their rung keeps them at
      // admin / owner above it (kbaccess.ResolveRole).
      const { data: { role } } = await axios.post<{ role: KbRole }>(
        `${API_BASE_URL}/api/kb/${encodeURIComponent(id)}/join`,
      );
      setCurrentKb(current => current?.id === id
        ? {
            ...current, myRole: current.myRole ?? 'view', effectiveRole: role,
            roleOrigin: !current.roleOrigin || current.roleOrigin === 'public' ? 'member' : current.roleOrigin,
          }
        : current);
      void fetchKBs();
      return role;
    } catch (err) {
      toast.error(userErrorMessage(err, t, { fallbackKey: 'joinTopicError' }));
      return null;
    } finally {
      joining.current.delete(id);
    }
  }, [fetchKBs, setCurrentKb, t, toast]);

  /* `handleCreateGlobalKB` stood here and is deleted (developer ruling,
     18.09.2026): a topic is not CREATED global, it is created private and
     promoted. It POSTed /api/admin/global-kbs, which the „Globale KB erstellen"
     tile on „Geteiltes Wissen" was the only caller of. Promotion is the admin
     KB overview's publish action (POST /api/admin/kb/{id}/publish, gated on
     admin|superadmin in `KBOverviewDashboard`). The backend endpoint is
     untouched — this removes the app's path to it, not the route. */

  // The star changes only the favorite flag, including on an open topic.
  const favoriting = useRef(new Set<string>());
  const handleToggleFavorite = useCallback(async (
    kb: Pick<KnowledgeBase, 'id' | 'isFavorite'>,
    e?: React.MouseEvent,
  ): Promise<boolean> => {
    e?.stopPropagation();
    if (favoriting.current.has(kb.id)) return false;
    favoriting.current.add(kb.id);
    const next = !kb.isFavorite;
    const setFavorite = (isFavorite: boolean) => {
      const patch = (row: KnowledgeBase) => row.id === kb.id ? { ...row, isFavorite } : row;
      setKbs(prev => prev.map(patch));
      setGlobalKbs(prev => prev.map(patch));
      setCurrentKb(prev => prev ? patch(prev) : prev);
    };
    setFavorite(next);
    try {
      const url = `${API_BASE_URL}/api/kb/${encodeURIComponent(kb.id)}/favorite`;
      if (next) await axios.put(url);
      else await axios.delete(url);
      setFavorite(next);
      return true;
    } catch (err) {
      setFavorite(!next);
      toast.error(userErrorMessage(err, t, { fallbackKey: 'favoriteError' }));
      return false;
    } finally {
      favoriting.current.delete(kb.id);
    }
  }, [setCurrentKb, toast, t]);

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
    handleToggleFavorite, joinTopic, handleDeleteGlobalKB,
  };
}
