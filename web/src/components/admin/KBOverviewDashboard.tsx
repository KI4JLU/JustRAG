import { useState, useEffect, useCallback, useMemo, useId } from 'react';
import axios from 'axios';
import { RefreshCw, AlertTriangle, Search, ChevronDown, Hourglass, Play, XCircle, Trash2, UserCog, Globe, FileText, ShieldAlert, SlidersHorizontal } from 'lucide-react';
import {
    ActionMenu, Alert, AlertDescription, Badge, Button, Card, Checkbox, DashboardLayout, Input, Label, ListToolbar, Popover,
    PopoverContent, PopoverTrigger, Spinner, Stack, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, cn,
    useSettingsSearch, type ActionMenuItem,
} from '@ki4jlu/design-system';
import { userErrorMessage } from '../../utils/userErrors';
import { COMPACT_INPUT } from '../form/SettingsFieldRow';
import { formatRelative } from '../../utils/dates';
import { translations } from '../../i18n/translations';
import { API_BASE_URL } from '../../api';
import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { KbDeleteDialog } from './KbDeleteDialog';
import { KbPublishDialog } from './KbPublishDialog';
import { KbTransferOwnerDialog } from './KbTransferOwnerDialog';

/* ---------------------------------------------------------------------------
 * Shell: the design system's `DashboardLayout` template (card KI-714,
 * Stage 4b).
 *
 * What this file uses the slots for:
 *   toolbar -> `ListToolbar` (search field left, column-picker right). This is
 *              a LAYOUT CHANGE: the search field and the column picker used to
 *              sit in the same row as the heading. `toolbar` renders ABOVE the
 *              PageHeader, which is the template's documented place for a
 *              list's search/filter row, so the two controls move up one row.
 *   actions -> auto-refresh checkbox + refresh button (page actions, so they
 *              stay on the heading row).
 *   stats   -> the three queue-summary cards.
 *   children-> error, loading and the table.
 *
 * THE TABLE is the DS `Table` in a framed container (developer, 2026-10-26: the list follows the
 * app's list style, and it has to fit the admin dialog's content pane): no inline style objects, the
 * badges are DS `Badge`s, and the row actions are one ⋯ `ActionMenu` per row. The „Aktivität" cell
 * shows its web and API turns itself (no tooltip); the column still sorts by their sum. The
 * „Veröffentlicht" badge belongs to public KBs only: `is_published` defaults to true for every KB
 * and only means something once a KB is public (docs/kb-access.md, staged publishing).
 *
 * That open question is closed: design-system v0.24.0 added `headingLevel`,
 * this call site passes 2 (card KI-743), and `src/components/admin/AdminUI.headings.test.tsx`
 * pins the count in the composition where it matters.
 * TODO: no visual confirmation in this pass; the stories exist for the
 * developer's both-theme pass.
 * ------------------------------------------------------------------------- */

interface QueueStats {
    waiting: number;
    active: number;
    failed: number;
}

// Per-source-kind sync status (Wave-4 Task 7 / W4-R9). One entry per kind
// ("rss" | "confluence" | "git") the KB actually has sources of — a healthy
// RSS feed must not hide a git source that has never succeeded.
interface SyncKindStatus {
    kind: string;
    lastSyncAt?: string;
    syncSucceeded: boolean;
    syncFailing: boolean;
    sourceCount: number;
}

interface KBRow {
    id: string;
    name: string;
    ownerName?: string;
    ownerId?: string;
    ownerUsername?: string;
    isGlobal: boolean;
    isPublished: boolean;
    /** Somebody besides the owner is a member (kbaccess.SharedSQL). */
    shared?: boolean;
    fileCount: number;
    totalSizeBytes: number;
    failedFileCount: number;
    processingFileCount: number;
    webTurns: number;
    apiTurns: number;
    chatCount: number;
    lastFileUploadAt?: string;
    lastTurnAt?: string;
    createdAt: string;
    // Freshness (Wave-3 Task 5/6). All optional on the wire — a KB with no
    // files, or no RSS/Confluence/git source, sends none of these.
    oldestFileAt?: string;
    staleFileCount?: number;
    staleShare?: number;
    lastSyncAt?: string;
    syncSucceeded?: boolean;
    syncFailing?: boolean;
    syncKinds?: string[];
    // Per-kind breakdown (Wave-4 Task 7). Empty/absent for a KB with no
    // external sources, same as syncKinds above.
    syncByKind?: SyncKindStatus[];
    // RAGAS 24h sample stats (Wave-5 Task 2). Absent for a KB with no
    // samples in the trailing 24h window — distinct from a zeroed block.
    ragas?: RagasStats;
    // Files the ingest prompt-injection screen flagged (Wave-5 Task 6).
    // Always sent, 0 for a KB with no external sources — optional here only
    // so a pod serving the previous image does not break the column.
    injectionFlagged?: number;
}

interface RagasStats {
    n24h: number;
    faithfulness?: number;
    answerRelevance?: number;
    contextPrecision?: number;
}

interface OverviewResponse {
    rows: KBRow[];
    queueSummary: Record<string, QueueStats>;
    timestamp: string;
    // Threshold (days) behind staleFileCount/staleShare above — global
    // kb_stale_days, default 180. Surfaced in the colStaleShare tooltip.
    staleDays?: number;
}

type SortKey = keyof Pick<KBRow,
    'name' | 'ownerName' | 'fileCount' | 'totalSizeBytes' | 'failedFileCount' |
    'processingFileCount' | 'chatCount' | 'createdAt' | 'injectionFlagged' |
    'oldestFileAt' | 'staleShare' | 'lastSyncAt'>
    | 'lastActivity' | 'activity' | 'ragasN24h';

// n24h is the sort value for the ragasN24h column — nested under row.ragas,
// so it cannot be read via a[sortKey] like the other numeric columns.
function ragasN24h(row: KBRow): number | undefined {
    return row.ragas?.n24h;
}

// "n · F 0.61 / AR 0.98 / CP 0.47" with a dash for any missing metric — a
// judge prompt that failed leaves that one mean nil (see RagasStats' backend
// doc comment), which must not be conflated with a score of exactly zero.
function formatRagasCell(row: KBRow): string {
    if (!row.ragas) return '—';
    const fmt = (v?: number) => (v != null ? v.toFixed(2) : '–');
    return `${row.ragas.n24h} · F ${fmt(row.ragas.faithfulness)} / AR ${fmt(row.ragas.answerRelevance)} / CP ${fmt(row.ragas.contextPrecision)}`;
}

interface ColumnDef {
    key: SortKey;
    label: string;
    numeric?: boolean;
    optional?: boolean;
    /** The header is this icon alone; `label` stays its accessible name and `tooltip` (default: the label) its hover text. */
    icon?: React.ReactNode;
    tooltip?: string;
    /**
     * The words the header shows INSTEAD of the label, for a column whose cells hold a pair of figures
     * (Web · API): the label stays the accessible name, hidden.
     */
    suffix?: string;
}

// Most-recent of lastFileUploadAt / lastTurnAt, as a timestamp (NaN if neither).
function mergedActivityTs(row: KBRow): number {
    const a = row.lastFileUploadAt ? new Date(row.lastFileUploadAt).getTime() : NaN;
    const b = row.lastTurnAt ? new Date(row.lastTurnAt).getTime() : NaN;
    if (Number.isNaN(a) && Number.isNaN(b)) return NaN;
    if (Number.isNaN(a)) return b;
    if (Number.isNaN(b)) return a;
    return Math.max(a, b);
}

// The raw ISO string of whichever of the two timestamps is the most recent.
function mergedActivityIso(row: KBRow): string | undefined {
    const a = row.lastFileUploadAt ? new Date(row.lastFileUploadAt).getTime() : NaN;
    const b = row.lastTurnAt ? new Date(row.lastTurnAt).getTime() : NaN;
    if (Number.isNaN(a) && Number.isNaN(b)) return undefined;
    if (Number.isNaN(a)) return row.lastTurnAt;
    if (Number.isNaN(b)) return row.lastFileUploadAt;
    return a >= b ? row.lastFileUploadAt : row.lastTurnAt;
}

// syncKindRank orders a per-kind sync status from worst to best: a kind that
// has never succeeded is worse than one that is currently failing but has
// succeeded before, which is worse than a healthy kind (W4-R9 — the whole
// point is that a single healthy kind must not mask a worse one).
function syncKindRank(k: SyncKindStatus): number {
    if (!k.syncSucceeded) return 0;
    if (k.syncFailing) return 1;
    return 2;
}

// The worst-ranked entry in row.syncByKind, or undefined for a KB with no
// per-kind breakdown (no external sources, or an older backend response).
function worstSyncKind(row: KBRow): SyncKindStatus | undefined {
    if (!row.syncByKind || row.syncByKind.length === 0) return undefined;
    return [...row.syncByKind].sort((a, b) => syncKindRank(a) - syncKindRank(b))[0];
}

// Label for one sync kind. t() returns the KEY when a translation is missing,
// so an unknown kind would render "syncKindLabel_svn" at the operator; fall
// back to the raw kind string instead. The lookup goes against the translation
// table rather than t()'s return value because "did t() find it?" is not
// answerable from the return value alone — the key IS the fallback.
function syncKindLabel(t: (key: string) => string, kind: string): string {
    const key = `syncKindLabel_${kind}`;
    return key in translations ? t(key) : kind;
}

// Tooltip text listing EVERY sync kind with its own last-sync time (raw ISO,
// matching the other columns' title convention) — the cell above shows only
// the worst kind, this is where an operator finds the other ones. Falls back
// to the pre-Wave-4 syncKinds + single lastSyncAt tooltip when no per-kind
// breakdown is present.
function syncTooltip(row: KBRow, t: (key: string) => string): string | undefined {
    if (row.syncByKind && row.syncByKind.length > 0) {
        return row.syncByKind
            .map((k) => {
                const label = syncKindLabel(t, k.kind);
                const when = k.lastSyncAt ?? '—';
                return k.syncSucceeded ? `${label}: ${when}` : `${label}: ${when} (${t('syncNeverSucceeded')})`;
            })
            .join(' · ');
    }
    // syncKinds is the missing half of "5 days ago": which source kinds
    // that timestamp describes (rss / confluence / git).
    return [row.syncKinds?.length ? row.syncKinds.join(', ') : null, row.lastSyncAt]
        .filter(Boolean).join(' · ') || undefined;
}

// Aktivität = every accepted turn on every surface. One combined column
// (web + API) keeps an already-wide table narrow; the split rides the tooltip.
function turnTotal(row: KBRow): number {
    return (row.webTurns ?? 0) + (row.apiTurns ?? 0);
}

// Sort comparator for the "Last sync" column (Wave-4 Task 7 fix round 1):
// the cell displays the WORST kind, so the column must sort by that same
// severity — never-succeeded, then currently-failing, then healthy — before
// falling back to that kind's own timestamp for a tie. Ascending numeric
// order on syncKindRank (0 = worst) is exactly descending order on
// "urgency" (2 - rank), i.e. ascending puts problems on top; the caller's
// sortAsc flip mirrors that for the other direction, same as every other
// numeric column in this table.
//
// A row with no per-kind breakdown (no external sources at all, or an
// older cached response) falls back to row.lastSyncAt directly and is
// treated as the same severity tier as a healthy kind, so it sorts purely
// by timestamp among rows lacking a real breakdown. A row with neither a
// breakdown nor a lastSyncAt has nothing to rank on and sorts last
// regardless of direction — matching the "nullish sorts last" convention
// the generic branch below uses for every other column, which is why the
// direction flip is applied here (not by the caller) and skipped for that
// case specifically.
function compareSyncUrgency(a: KBRow, b: KBRow, sortAsc: boolean): number {
    const wa = worstSyncKind(a);
    const wb = worstSyncKind(b);
    const ta = wa ? wa.lastSyncAt : a.lastSyncAt;
    const tb = wb ? wb.lastSyncAt : b.lastSyncAt;
    const hasA = wa != null || ta != null;
    const hasB = wb != null || tb != null;
    if (!hasA && !hasB) return 0;
    if (!hasA) return 1;
    if (!hasB) return -1;

    const ra = wa ? syncKindRank(wa) : 2;
    const rb = wb ? syncKindRank(wb) : 2;
    const cmp = ra !== rb ? ra - rb : (ta ?? '').localeCompare(tb ?? '');
    return sortAsc ? cmp : -cmp;
}

function formatBytes(bytes: number): string {
    if (bytes <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

const QUEUE_NAMES = ['rag-quick', 'rag-heavy', 'rag-batch'];

export interface KBOverviewDashboardProps {
    /**
     * „RAG-Settings" in a row's ⋯ menu: opens that topic's RAG configuration
     * (KbSettingsPanel) — its one entry point, for system admins, on shared
     * and public topics and their own. Absent = no entry.
     */
    onOpenRagSettings?: (kb: { id: string; name: string }) => void;
}

export default function KBOverviewDashboard({ onOpenRagSettings }: KBOverviewDashboardProps) {
    const { t, language } = useTheme();
    const { removeTopicChats } = useChatHistory();
    const settingsSearch = useSettingsSearch();
    const { user } = useAuth();
    // Delete and transfer stay superadmin-only. Publishing does not: it sits on
    // adminChain server-side (POST /api/admin/kb/{id}/publish), so plain system
    // admins get that one action — and therefore the actions column — too.
    const canManage = user?.role === 'superadmin';
    const canPublish = user?.role === 'admin' || user?.role === 'superadmin';
    // The RAG configuration: system admins, on shared and public topics
    // whatever their role in them, and on their own (kbaccess.SystemAdminMayOperate)
    // — somebody else's topic nobody shares stays private, its evals would read
    // its content.
    const openRagSettings = canPublish ? onOpenRagSettings : undefined;
    const showActions = canManage || canPublish;
    const [deleteTarget, setDeleteTarget] = useState<KBRow | null>(null);
    const [publishTarget, setPublishTarget] = useState<KBRow | null>(null);
    const [transferTarget, setTransferTarget] = useState<KBRow | null>(null);
    const [actionBusy, setActionBusy] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);
    const [data, setData] = useState<OverviewResponse | null>(null);
    const [loading, setLoading] = useState(true);
    const [refreshing, setRefreshing] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [autoRefresh, setAutoRefresh] = useState(false);
    const [sortKey, setSortKey] = useState<SortKey>('name');
    const [sortAsc, setSortAsc] = useState(true);
    const [search, setSearch] = useState('');
    const [optionalVisible, setOptionalVisible] = useState<Record<string, boolean>>({
        processingFileCount: false,
        chatCount: false,
        createdAt: false,
        oldestFileAt: false,
        staleShare: false,
        lastSyncAt: false,
        ragasN24h: false,
    });
    // The DS Checkbox is a Radix <button role="checkbox">, which IS a labelable
    // element per HTML 4.10.4, so `Label htmlFor` + `Checkbox id` is a real
    // label/control pair. React generates the ids so no two mounts collide.
    const autoRefreshId = useId();
    const columnIdPrefix = useId();

    const fetchData = useCallback(async () => {
        setRefreshing(true);
        try {
            const res = await axios.get(`${API_BASE_URL}/api/admin/kb-overview`);
            setData(res.data as OverviewResponse);
            setError(null);
        } catch (err: unknown) {
            setError(userErrorMessage(err, t, { fallbackKey: 'kbOverviewLoadError' }));
        } finally {
            setLoading(false);
            setRefreshing(false);
        }
    }, [t]);

    const confirmDelete = useCallback(async () => {
        if (!deleteTarget) return;
        setActionBusy(true);
        try {
            await axios.delete(`${API_BASE_URL}/api/admin/kbs/${deleteTarget.id}`);
            removeTopicChats(deleteTarget.id);
            setDeleteTarget(null);
            setActionError(null);
            await fetchData();
        } catch (err: unknown) {
            setActionError(userErrorMessage(err, t, { fallbackKey: 'kbDeleteFailed' }));
        } finally {
            setActionBusy(false);
        }
    }, [deleteTarget, fetchData, removeTopicChats, t]);

    // Publishing flips visibility to 'public' and (server-side) forces
    // is_published = false, so the row's badges change in two ways at once. The
    // local patch keeps the row honest the instant the request returns; the
    // refetch behind it reconciles the derived columns (owner is cleared on
    // publish) without a page reload — same shape as confirmDelete above.
    const confirmPublish = useCallback(async () => {
        if (!publishTarget) return;
        setActionBusy(true);
        try {
            await axios.post(`${API_BASE_URL}/api/admin/kb/${publishTarget.id}/publish`);
            const publishedId = publishTarget.id;
            setData((prev) => prev && {
                ...prev,
                rows: prev.rows.map((r) => r.id === publishedId
                    ? { ...r, isGlobal: true, isPublished: false, ownerName: undefined, ownerId: undefined, ownerUsername: undefined }
                    : r),
            });
            setPublishTarget(null);
            setActionError(null);
            await fetchData();
        } catch (err: unknown) {
            setActionError(userErrorMessage(err, t, { fallbackKey: 'kbPublishFailed' }));
        } finally {
            setActionBusy(false);
        }
    }, [publishTarget, fetchData, t]);

    const confirmTransfer = useCallback(async (userId: string) => {
        if (!transferTarget) return;
        setActionBusy(true);
        try {
            await axios.patch(`${API_BASE_URL}/api/admin/kbs/${transferTarget.id}/owner`, { userId });
            setTransferTarget(null);
            setActionError(null);
            await fetchData();
        } catch (err: unknown) {
            setActionError(userErrorMessage(err, t, { fallbackKey: 'kbTransferFailed' }));
        } finally {
            setActionBusy(false);
        }
    }, [transferTarget, fetchData, t]);

    useEffect(() => { fetchData(); }, [fetchData]);

    useEffect(() => {
        if (!autoRefresh) return;
        const interval = setInterval(fetchData, 10000);
        return () => clearInterval(interval);
    }, [autoRefresh, fetchData]);

    const sortedRows = useMemo(() => {
        if (!data) return [];
        const needle = search.trim().toLowerCase();
        const rows = data.rows.filter((r) => !needle || r.name.toLowerCase().includes(needle));
        rows.sort((a, b) => {
            // 'lastActivity' is a synthetic column merging upload + message timestamps.
            if (sortKey === 'lastActivity') {
                const at = mergedActivityTs(a);
                const bt = mergedActivityTs(b);
                if (Number.isNaN(at) && Number.isNaN(bt)) return 0;
                if (Number.isNaN(at)) return 1;
                if (Number.isNaN(bt)) return -1;
                return sortAsc ? at - bt : bt - at;
            }
            if (sortKey === 'activity') {
                const cmp = turnTotal(a) - turnTotal(b);
                return sortAsc ? cmp : -cmp;
            }
            // A pod on the previous image sends no count: that reads as 0, not as "unknown, last".
            if (sortKey === 'injectionFlagged') {
                const cmp = (a.injectionFlagged ?? 0) - (b.injectionFlagged ?? 0);
                return sortAsc ? cmp : -cmp;
            }
            // 'lastSyncAt' sorts by the same worst-kind severity the cell
            // displays (never-succeeded > failing > ok), not the aggregate
            // MAX(success) timestamp — see compareSyncUrgency.
            if (sortKey === 'lastSyncAt') {
                return compareSyncUrgency(a, b, sortAsc);
            }
            // 'ragasN24h' is nested under row.ragas, so it cannot go through
            // the generic a[sortKey] lookup below.
            if (sortKey === 'ragasN24h') {
                const an = ragasN24h(a);
                const bn = ragasN24h(b);
                if (an == null && bn == null) return 0;
                if (an == null) return 1;
                if (bn == null) return -1;
                const cmp = an - bn;
                return sortAsc ? cmp : -cmp;
            }
            const av = a[sortKey];
            const bv = b[sortKey];
            // Nullish values sort last regardless of direction.
            if (av == null && bv == null) return 0;
            if (av == null) return 1;
            if (bv == null) return -1;
            let cmp: number;
            if (typeof av === 'number' && typeof bv === 'number') {
                cmp = av - bv;
            } else {
                cmp = String(av).localeCompare(String(bv));
            }
            return sortAsc ? cmp : -cmp;
        });
        return rows;
    }, [data, sortKey, sortAsc, search]);

    const toggleSort = (key: SortKey) => {
        if (key === sortKey) {
            setSortAsc(!sortAsc);
        } else {
            setSortKey(key);
            setSortAsc(true);
        }
    };

    const ALL_COLUMNS: ColumnDef[] = [
        { key: 'name', label: t('colName') },
        { key: 'ownerName', label: t('colOwner') },
        { key: 'fileCount', label: t('kbListColSources'), numeric: true, icon: <FileText size={16} aria-hidden="true" /> },
        { key: 'injectionFlagged', label: t('colSuspicious'), numeric: true, icon: <ShieldAlert size={16} aria-hidden="true" />, tooltip: t('colInjectionFlagged') },
        { key: 'failedFileCount', label: t('colFailed'), numeric: true, icon: <XCircle size={16} aria-hidden="true" /> },
        { key: 'totalSizeBytes', label: t('colSize'), numeric: true },
        { key: 'activity', label: t('colActivity'), numeric: true, suffix: 'Web · API' },
        { key: 'lastActivity', label: t('colLastActivity') },
        { key: 'processingFileCount', label: t('colProcessing'), numeric: true, optional: true },
        { key: 'chatCount', label: t('colChats'), numeric: true, optional: true },
        { key: 'createdAt', label: t('colCreated'), optional: true },
        { key: 'oldestFileAt', label: t('colOldestContent'), optional: true },
        { key: 'staleShare', label: t('colStaleShare'), numeric: true, optional: true },
        { key: 'lastSyncAt', label: t('colLastSync'), optional: true },
        { key: 'ragasN24h', label: t('colRagas'), numeric: true, optional: true },
    ];
    // An optional column the settings search names shows while it does, whatever the picker says.
    const searched = (c: ColumnDef) => settingsSearch.filtering && c.label.toLocaleLowerCase().includes(settingsSearch.query);
    const columns = ALL_COLUMNS.filter((c) => !c.optional || optionalVisible[c.key] || searched(c));
    const optionalColumns = ALL_COLUMNS.filter((c) => c.optional);

    // One ⋯ menu per row, as on every list of the app. isGlobal is the generated mirror of
    // (visibility = 'public'), so !isGlobal is exactly "still private" — the only state Publish accepts
    // (it answers 409 otherwise); the reverse direction lives in the global-KB admin tab. Delete and
    // transfer stay superadmin-only. „RAG-Settings" leads: it leaves the console for the topic's
    // RAG configuration page.
    const rowActions = (row: KBRow): ActionMenuItem[] => {
        const items: ActionMenuItem[] = [];
        if (openRagSettings && (row.isGlobal || row.shared || (!!user && row.ownerId === user.id))) {
            items.push({
                label: t('kbAdvancedSettings'),
                icon: <SlidersHorizontal size={16} aria-hidden="true" />,
                opensPage: true,
                onSelect: () => openRagSettings({ id: row.id, name: row.name }),
            });
        }
        if (canPublish && !row.isGlobal) {
            items.push({
                label: t('kbActionPublish'),
                icon: <Globe size={16} aria-hidden="true" />,
                separatorBefore: items.length > 0,
                onSelect: () => { setActionError(null); setPublishTarget(row); },
            });
        }
        if (canManage && !row.isGlobal) {
            items.push({
                label: t('kbActionTransfer'),
                icon: <UserCog size={16} aria-hidden="true" />,
                onSelect: () => { setActionError(null); setTransferTarget(row); },
            });
        }
        if (canManage) {
            items.push({
                label: t('kbActionDelete'),
                icon: <Trash2 size={16} aria-hidden="true" />,
                destructive: true,
                separatorBefore: items.length > 0,
                onSelect: () => { setActionError(null); setDeleteTarget(row); },
            });
        }
        return items;
    };

    const renderCell = (row: KBRow, key: SortKey): React.ReactNode => {
        switch (key) {
            case 'name':
                return (
                    <>
                        {row.name}
                        {/* Only a public KB can be published: for a private one is_published is just its default (true). */}
                        {row.isGlobal && <Badge tone="primary" className="ml-1.5">{t('globalBadge')}</Badge>}
                        {row.isGlobal && (row.isPublished
                            ? <Badge className="ml-1.5">{t('published')}</Badge>
                            : <Badge tone="warning" className="ml-1.5" title={t('kbStagedHint')}>{t('kbStagedBadge')}</Badge>)}
                    </>
                );
            case 'ownerName':
                return row.ownerName ?? '—';
            case 'fileCount':
                return row.fileCount;
            case 'injectionFlagged': {
                // Files the ingest screening flagged: advisory, so a warning pill only when there are any.
                const n = row.injectionFlagged ?? 0;
                return n > 0 ? <Badge tone="warning">{n}</Badge> : 0;
            }
            case 'totalSizeBytes':
                return formatBytes(row.totalSizeBytes);
            case 'failedFileCount':
                return (
                    <>
                        {row.failedFileCount > 0 && <AlertTriangle size={14} style={{ verticalAlign: 'middle', marginRight: 4 }} />}
                        {row.failedFileCount}
                    </>
                );
            case 'activity':
                // Both numbers in the cell, web then API as the header says (no tooltip, no repeated words);
                // the column still sorts by their sum.
                return <span className="tabular-nums">{row.webTurns ?? 0} · {row.apiTurns ?? 0}</span>;
            case 'processingFileCount':
                return row.processingFileCount;
            case 'chatCount':
                return row.chatCount;
            case 'lastActivity':
                return formatRelative(mergedActivityIso(row), language);
            case 'createdAt':
                return formatRelative(row.createdAt, language);
            case 'oldestFileAt':
                return formatRelative(row.oldestFileAt, language);
            case 'staleShare':
                return row.staleShare != null ? `${Math.round(row.staleShare * 100)}%` : '—';
            case 'lastSyncAt': {
                // W4-R9: with a per-kind breakdown, show the WORST kind
                // (never-succeeded beats currently-failing beats healthy) so
                // one healthy RSS feed cannot hide a git/Confluence source
                // that has never synced. Falls back to the pre-Wave-4
                // aggregate-only rendering when no breakdown is present.
                const worst = worstSyncKind(row);
                if (worst) {
                    const neverSucceeded = !worst.syncSucceeded;
                    const badge = neverSucceeded || worst.syncFailing;
                    return (
                        <>
                            {badge && (
                                <span
                                    data-testid="kb-sync-failing-badge"
                                    title={neverSucceeded ? t('syncNeverSucceeded') : t('kbSyncFailing')}
                                >
                                    <AlertTriangle size={14} style={{ verticalAlign: 'middle', marginRight: 4, color: 'var(--error-text)' }} />
                                </span>
                            )}
                            {syncKindLabel(t, worst.kind)}: {worst.lastSyncAt ? formatRelative(worst.lastSyncAt, language) : '—'}
                        </>
                    );
                }
                if (!row.lastSyncAt) return '—';
                // syncSucceeded=false means the shown time is only the last
                // ATTEMPT (no success yet) — flag it the same way a currently
                // failing streak (syncFailing) is flagged, so an operator does
                // not read either as a healthy recent sync.
                const failing = row.syncFailing || row.syncSucceeded === false;
                return (
                    <>
                        {failing && (
                            <span data-testid="kb-sync-failing-badge" title={t('kbSyncFailing')}>
                                <AlertTriangle size={14} style={{ verticalAlign: 'middle', marginRight: 4, color: 'var(--error-text)' }} />
                            </span>
                        )}
                        {formatRelative(row.lastSyncAt, language)}
                    </>
                );
            }
            case 'ragasN24h':
                return formatRagasCell(row);
            default:
                return null;
        }
    };

    return (
        <DashboardLayout
            /* This page is NESTED: AdminUI.tsx renders it inside its own
             * <header><h1>Admin Dashboard</h1>, so a second <h1> here gave the
             * admin area two top-level headings. `headingLevel` (design system
             * v0.24.0, card KI-743) puts the page title one level down, where
             * the document outline says it belongs. The KI-714 workaround that
             * used to sit on this call site — `[&>header_h1]:m-0
             * [&>header_p]:m-0`, neutralising index.css's `@layer base` h1-h6/p
             * `margin: revert` — is gone with the same release: PageHeader now
             * carries `m-0` on its heading and description itself. The story's
             * CSSOM oracle still asserts the computed 0px, so the guarantee is
             * pinned on the component instead of on this line. */
            headingLevel={2}
            // The admin console's section pane sets the insets, as for every other section.
            className="max-w-none p-0 md:p-0"
            title={t('adminTabKbOverview')}
            toolbar={
                <ListToolbar
                    search={
                        <Input
                            type="text"
                            value={search}
                            onChange={(e) => setSearch(e.target.value)}
                            placeholder={t('kbSearchPlaceholder')}
                            aria-label={t('kbSearchPlaceholder')}
                            leadingIcon={<Search size={16} />}
                            className={COMPACT_INPUT}
                        />
                    }
                    filters={
                        /* Replaces a hand-built popover: a raw <button>
                         * trigger, an absolutely positioned `role="menu"` div
                         * and a `document.mousedown` listener in a useEffect to
                         * close it. The DS Popover (Radix) owns the open state,
                         * `aria-expanded`, the outside-click dismissal, Escape
                         * and focus return — so the `columnsMenuOpen` state and
                         * the `columnsMenuRef` effect are both gone.
                         *
                         * `FilterMenu` would have been the DS's toolbar
                         * dropdown, but it is strictly SINGLE-select
                         * (`value`/`defaultValue`/`onChange`) and this is a
                         * multi-select column picker, so Popover + Checkbox is
                         * the sanctioned composition instead. */
                        <Popover>
                            {/* The trigger is 36px, the height of the compact search field next to it. */}
                            <PopoverTrigger asChild>
                                <Button variant="outline" size="sm" className="h-9" aria-label={t('columnsToggle')}>
                                    {t('columnsToggle')} <ChevronDown size={15} aria-hidden="true" />
                                </Button>
                            </PopoverTrigger>
                            <PopoverContent align="end" className="w-auto min-w-[180px] p-2">
                                <Stack gap="sm">
                                    {optionalColumns.map((c) => (
                                        <div key={c.key} className="flex items-center gap-2">
                                            <Checkbox
                                                id={`${columnIdPrefix}-${c.key}`}
                                                checked={!!optionalVisible[c.key]}
                                                onCheckedChange={(next) => setOptionalVisible((prev) => ({ ...prev, [c.key]: next === true }))}
                                            />
                                            <Label htmlFor={`${columnIdPrefix}-${c.key}`} className="cursor-pointer">
                                                {c.label}
                                            </Label>
                                        </div>
                                    ))}
                                </Stack>
                            </PopoverContent>
                        </Popover>
                    }
                />
            }
            actions={
                <>
                    <div className="flex items-center gap-2">
                        {/* Checkbox, not Switch: this replaces a native
                          * checkbox one-for-one, and turning it into a Switch
                          * would be a semantic and visual change this card has
                          * no mandate for. Flagged as an open question — the
                          * value DOES apply immediately, which is the case
                          * Switch exists for. */}
                        <Checkbox
                            id={autoRefreshId}
                            checked={autoRefresh}
                            onCheckedChange={(next) => setAutoRefresh(next === true)}
                        />
                        <Label htmlFor={autoRefreshId} className="cursor-pointer">
                            {t('kbAutoRefresh')}
                        </Label>
                    </div>
                    <Button onClick={fetchData} disabled={refreshing}>
                        {refreshing
                            ? <Spinner size="sm" label={t('loading')} />
                            : <RefreshCw size={16} aria-hidden="true" />}
                        {t('refresh')}
                    </Button>
                </>
            }
            stats={
                <>
                    {QUEUE_NAMES.map((q) => {
                        const s = data?.queueSummary?.[q] ?? { waiting: 0, active: 0, failed: 0 };
                        return (
                            <Card key={q} className="p-4">
                                <div className="mb-1 text-sm text-on-surface-variant">{q}</div>
                                <div className="flex gap-4">
                                    <span title={t('queueWaiting')} className="inline-flex items-center gap-1">
                                        <Hourglass size={14} aria-hidden="true" /> {s.waiting}
                                    </span>
                                    <span title={t('queueActive')} className="inline-flex items-center gap-1">
                                        <Play size={14} aria-hidden="true" /> {s.active}
                                    </span>
                                    <span
                                        title={t('queueFailed')}
                                        className={cn('inline-flex items-center gap-1', s.failed > 0 && 'text-error')}
                                    >
                                        <XCircle size={14} aria-hidden="true" /> {s.failed}
                                    </span>
                                </div>
                            </Card>
                        );
                    })}
                </>
            }
        >
            {error && (
                <Alert tone="error" live="assertive">
                    <AlertDescription>{error}</AlertDescription>
                </Alert>
            )}
            {loading && (
                <div className="flex items-center gap-2 text-on-surface-variant">
                    <Spinner size="sm" label={t('loading')} />
                    <span aria-hidden="true">{t('loading')}</span>
                </div>
            )}

            {!loading && data && (
                // The DS table in a framed container, like the lists of the app (rounded border, hover-tinted
                // rows); it scrolls sideways inside the frame when the columns do not fit.
                <Table variant="grid" containerClassName="rounded-xl border border-outline-variant">
                    <TableHeader>
                        <TableRow className="hover:bg-transparent">
                            {columns.map((c) => (
                                <TableHead
                                    key={c.key}
                                    wrap="words"
                                    aria-sort={sortKey === c.key ? (sortAsc ? 'ascending' : 'descending') : undefined}
                                    className={`whitespace-nowrap ${c.numeric ? 'text-right' : 'text-left'}`}
                                >
                                    {/* The header's name is a button: it is what the keyboard reaches and activates to sort. */}
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        className="h-auto p-0 font-semibold"
                                        title={c.icon ? (c.tooltip ?? c.label) : undefined}
                                        onClick={() => toggleSort(c.key)}
                                    >
                                        {c.icon
                                            // An icon-only header keeps its name for screen readers.
                                            ? <><span className="sr-only">{c.label}</span><span className="inline-flex align-middle">{c.icon}</span></>
                                            : c.suffix
                                                // The pair of figures names itself; „Aktivität" would only widen the column.
                                                ? <><span className="sr-only">{c.label}</span>{c.suffix}</>
                                                : c.label}
                                        {sortKey === c.key ? (sortAsc ? ' ▲' : ' ▼') : ''}
                                    </Button>
                                </TableHead>
                            ))}
                            {showActions && (
                                <TableHead className="w-12 text-right">
                                    <span className="sr-only">{t('colActions')}</span>
                                </TableHead>
                            )}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {sortedRows.map((row) => {
                            const hasFailed = row.failedFileCount > 0;
                            const actions = rowActions(row);
                            return (
                                <TableRow key={row.id} className={hasFailed ? 'bg-error/5' : undefined}>
                                    {columns.map((c, idx) => {
                                        const classes = [c.numeric ? 'text-right' : 'text-left'];
                                        // The name is the one free-text column; letting it wrap is what keeps a
                                        // long KB name from widening the table past its frame.
                                        // The free-text columns (name, and the relative dates) may wrap; the figures never do.
                                        classes.push(c.key === 'name' ? 'min-w-[9rem]' : c.key === 'lastActivity' ? 'min-w-[5.5rem]' : 'whitespace-nowrap');
                                        if (c.key === 'failedFileCount' && hasFailed) classes.push('text-error');
                                        if (c.key === 'processingFileCount' && row.processingFileCount > 0) classes.push('text-primary');
                                        if (idx === 0 && hasFailed) classes.push('border-l-[3px] border-error');
                                        // Tooltips only carry what a cell cannot show: the exact timestamp behind a
                                        // relative date, the fraction behind a percentage. (Activity, last activity
                                        // and the suspicious-file count have none.)
                                        const title = c.key === 'createdAt'
                                            ? row.createdAt
                                            : c.key === 'oldestFileAt'
                                                ? row.oldestFileAt
                                                : c.key === 'staleShare'
                                                    ? `${row.staleFileCount ?? 0}/${row.fileCount} > ${data?.staleDays ?? 180}d`
                                                    : c.key === 'lastSyncAt'
                                                        ? syncTooltip(row, t)
                                                        : c.key === 'ragasN24h'
                                                            ? t('colRagasTooltip')
                                                            : undefined;
                                        return (
                                            <TableCell key={c.key} wrap={c.key === 'name' || c.key === 'lastActivity' ? 'words' : undefined} className={classes.join(' ')} title={title}>
                                                {renderCell(row, c.key)}
                                            </TableCell>
                                        );
                                    })}
                                    {showActions && (
                                        <TableCell className="text-right">
                                            <ActionMenu
                                                label={`${t('kbActions')}: ${row.name}`}
                                                actions={actions}
                                                align="end"
                                            />
                                        </TableCell>
                                    )}
                                </TableRow>
                            );
                        })}
                        {sortedRows.length === 0 && (
                            <TableRow>
                                <TableCell colSpan={columns.length + (showActions ? 1 : 0)}>{t('kbNoKnowledgeBases')}</TableCell>
                            </TableRow>
                        )}
                    </TableBody>
                </Table>
            )}

            {deleteTarget && (
                <KbDeleteDialog
                    kbName={deleteTarget.name}
                    isGlobal={deleteTarget.isGlobal}
                    fileCount={deleteTarget.fileCount}
                    sizeLabel={formatBytes(deleteTarget.totalSizeBytes)}
                    chatCount={deleteTarget.chatCount}
                    busy={actionBusy}
                    error={actionError}
                    onCancel={() => { setDeleteTarget(null); setActionError(null); }}
                    onConfirm={confirmDelete}
                />
            )}
            {publishTarget && (
                <KbPublishDialog
                    kbName={publishTarget.name}
                    busy={actionBusy}
                    error={actionError}
                    onCancel={() => { setPublishTarget(null); setActionError(null); }}
                    onConfirm={confirmPublish}
                />
            )}
            {transferTarget && (
                <KbTransferOwnerDialog
                    kbName={transferTarget.name}
                    currentOwnerId={transferTarget.ownerId ?? null}
                    currentOwnerName={transferTarget.ownerName ?? null}
                    busy={actionBusy}
                    error={actionError}
                    onCancel={() => { setTransferTarget(null); setActionError(null); }}
                    onConfirm={confirmTransfer}
                />
            )}
        </DashboardLayout>
    );
}
