import { useState, useEffect, useCallback, useMemo, useId, useDeferredValue, type ReactNode } from 'react';
import axios from 'axios';
import { AlertTriangle, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, ChevronsUpDown, RefreshCw, Search } from 'lucide-react';
import {
    Alert, AlertAction, AlertDescription, Button, Checkbox, FilterChips, FilterMenu, IconAction, Input, Label,
    Popover, PopoverContent, PopoverTrigger, Spinner, Stack, Table, TableBody, TableCell, TableHead, TableHeader,
    TableRow, cn, fieldVariants, useSettingsSearch,
} from '@ki4jlu/design-system';
import { createPortal } from 'react-dom';
import { userErrorMessage } from '../../utils/userErrors';
import { COMPACT_INPUT } from '../form/SettingsFieldRow';
import { formatRelative } from '../../utils/dates';
import { translations } from '../../i18n/translations';
import { API_BASE_URL } from '../../api';
import { useChatHistory } from '../../contexts/ChatHistoryContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useIsMobile } from '../../hooks/useIsMobile';
import { KbDeleteDialog } from './KbDeleteDialog';
import { KbPublishDialog } from './KbPublishDialog';
import { KbTransferOwnerDialog } from './KbTransferOwnerDialog';
import { AdminKbSettingsDialog } from './AdminKbSettingsDialog';
import { KbOverviewCard, KbOverviewTableRow, type ExtraCell, type RowAction } from './KbOverviewRows';
import { NARROW_HIDDEN, severityOf } from './kbOverviewSeverity';

/* ---------------------------------------------------------------------------
 * The admin console's „Themen-Übersicht": every topic of the instance, for
 * system admins (#333). No page shell: it lives in the admin console's section pane.
 *
 *   row 1 -> search (name or owner), sort menu, „Kennzahlen" (the optional
 *            figures), refresh.
 *   row 2 -> filter chips (all / shared / global / with problems), auto-refresh.
 *   then  -> a warning when topics have failed or flagged sources, the list
 *            and the pager.
 *
 * The list is the DS `Table` on a wide screen and a card per topic on a phone
 * (useIsMobile). Either renders ONE page (20/50/100 topics), so an instance
 * with hundreds of topics mounts one page of memoised rows, not all of them.
 * The queue figures live in System Health; this view is about topics.
 *
 * The ⋯ menu's „Bearbeiten" opens the topic's settings over the console
 * (AdminKbSettingsDialog), as „Globale Themen" does: for system admins on
 * global and shared topics and their own — the same topics „RAG-Settings"
 * reaches (kbaccess.SystemAdminMayOperate), where the server's role ladder
 * makes them a topic admin.
 * ------------------------------------------------------------------------- */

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
    // queueSummary is in the response too; System Health shows the queues.
    timestamp: string;
    // Threshold (days) behind staleFileCount/staleShare above — global
    // kb_stale_days, default 180. Surfaced in the colStaleShare tooltip.
    staleDays?: number;
}

type SortKey = keyof Pick<KBRow,
    'name' | 'ownerName' | 'fileCount' | 'totalSizeBytes' | 'failedFileCount' |
    'processingFileCount' | 'chatCount' | 'createdAt' | 'injectionFlagged' |
    'oldestFileAt' | 'staleShare' | 'lastSyncAt'>
    | 'lastActivity' | 'activity' | 'ragasN24h' | 'status';

// Status sorts by the worst state first: failed sources, then flagged, then in progress.
/** Failed sources weigh most, then flagged, then in progress; ascending = healthiest first. */
function compareStatus(a: KBRow, b: KBRow): number {
    return (a.failedFileCount - b.failedFileCount)
        || ((a.injectionFlagged ?? 0) - (b.injectionFlagged ?? 0))
        || (a.processingFileCount - b.processingFileCount);
}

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
    /** Centred, as the sources chip is. */
    center?: boolean;
    /** A second, quieter line under the header (the Web/API legend). */
    legend?: React.ReactNode;
    /** Left out while the pane is narrow (NARROW_HIDDEN), so the topic names keep their room. */
    wideOnly?: boolean;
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

type Filter = 'all' | 'shared' | 'global' | 'problems';

const PAGE_SIZES = [20, 50, 100];

/** Text and figures sort ascending first; counts, sizes and dates descending (largest, newest on top). */
/** Names start A–Z, last sync starts with the most urgent (compareSyncUrgency ascending), counts start high. */
function defaultAsc(key: SortKey): boolean {
    return key === 'name' || key === 'ownerName' || key === 'lastSyncAt';
}

function matchesFilter(row: KBRow, filter: Filter): boolean {
    switch (filter) {
        case 'shared': return !row.isGlobal && !!row.shared;
        case 'global': return row.isGlobal;
        case 'problems': return severityOf(row) !== null;
        default: return true;
    }
}

/** Page numbers to show: the first, the last and the current one with its neighbours; null is a gap. */
function pageWindow(page: number, count: number): (number | null)[] {
    const keep = new Set([1, count, page - 1, page, page + 1].filter((p) => p >= 1 && p <= count));
    const out: (number | null)[] = [];
    let prev = 0;
    for (const p of [...keep].sort((a, b) => a - b)) {
        if (p - prev > 1) out.push(null);
        out.push(p);
        prev = p;
    }
    return out;
}

export interface KBOverviewDashboardProps {
    /**
     * „RAG-Settings" in a row's ⋯ menu: opens that topic's RAG configuration
     * (KbSettingsPanel) — its one entry point, for system admins, on shared
     * and public topics and their own. Absent = no entry.
     */
    onOpenRagSettings?: (kb: { id: string; name: string }) => void;
    /**
     * The admin console's section title row (SettingsSection `actions`): the auto-refresh toggle and
     * the refresh button go there. Absent (a story, a test), they lead the list.
     */
    titleSlot?: HTMLElement | null;
}

export default function KBOverviewDashboard({ onOpenRagSettings, titleSlot }: KBOverviewDashboardProps) {
    const { t, language } = useTheme();
    const { removeTopicChats } = useChatHistory();
    const settingsSearch = useSettingsSearch();
    const { user } = useAuth();
    const isMobile = useIsMobile();
    // Delete and transfer stay superadmin-only. Publishing does not: it sits on
    // adminChain server-side (POST /api/admin/kb/{id}/publish), so plain system
    // admins get that one action — and therefore the actions column — too.
    const canManage = user?.role === 'superadmin';
    const isSystemAdmin = user?.role === 'admin' || user?.role === 'superadmin';
    const showActions = isSystemAdmin;
    const [deleteTarget, setDeleteTarget] = useState<KBRow | null>(null);
    const [publishTarget, setPublishTarget] = useState<KBRow | null>(null);
    const [transferTarget, setTransferTarget] = useState<KBRow | null>(null);
    const [editingId, setEditingId] = useState<string | null>(null);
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
    const deferredSearch = useDeferredValue(search);
    const [filter, setFilter] = useState<Filter>('all');
    const [page, setPage] = useState(1);
    const [pageSize, setPageSize] = useState(PAGE_SIZES[0]);
    const [optionalVisible, setOptionalVisible] = useState<Record<string, boolean>>({});
    const autoRefreshId = useId();
    const columnIdPrefix = useId();
    const pageSizeId = useId();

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
    // is_published = false. The local patch keeps the row honest the instant the
    // request returns; the refetch behind it reconciles the derived columns
    // (owner is cleared on publish).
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

    // The search narrows by name or owner; the counts on the chips follow it, so a chip
    // never promises rows the list then does not show.
    const searchedRows = useMemo(() => {
        if (!data) return [];
        const needle = deferredSearch.trim().toLocaleLowerCase();
        if (!needle) return data.rows;
        return data.rows.filter((r) => r.name.toLocaleLowerCase().includes(needle)
            || (r.ownerName ?? '').toLocaleLowerCase().includes(needle));
    }, [data, deferredSearch]);

    const counts = useMemo(() => {
        const c = { all: searchedRows.length, shared: 0, global: 0, problems: 0 };
        for (const r of searchedRows) {
            if (matchesFilter(r, 'shared')) c.shared++;
            if (r.isGlobal) c.global++;
            if (severityOf(r) !== null) c.problems++;
        }
        return c;
    }, [searchedRows]);

    // Problems across every topic, whatever the search: the warning speaks for the instance.
    const problemCount = useMemo(() => (data ? data.rows.filter((r) => severityOf(r) !== null).length : 0), [data]);

    const sortedRows = useMemo(() => {
        const rows = searchedRows.filter((r) => matchesFilter(r, filter));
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
            if (sortKey === 'status') {
                const cmp = compareStatus(a, b);
                return sortAsc ? cmp : -cmp;
            }
            // 'lastSyncAt' sorts by the same worst-kind severity the cell
            // displays (never-succeeded > failing > ok) — see compareSyncUrgency.
            if (sortKey === 'lastSyncAt') {
                return compareSyncUrgency(a, b, sortAsc);
            }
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
            const cmp = typeof av === 'number' && typeof bv === 'number' ? av - bv : String(av).localeCompare(String(bv));
            return sortAsc ? cmp : -cmp;
        });
        return rows;
    }, [searchedRows, filter, sortKey, sortAsc]);

    const pageCount = Math.max(1, Math.ceil(sortedRows.length / pageSize));
    const currentPage = Math.min(page, pageCount);
    const pageRows = useMemo(
        () => sortedRows.slice((currentPage - 1) * pageSize, currentPage * pageSize),
        [sortedRows, currentPage, pageSize],
    );

    const sortBy = (key: SortKey) => {
        setPage(1);
        if (key === sortKey) {
            setSortAsc(!sortAsc);
        } else {
            setSortKey(key);
            setSortAsc(defaultAsc(key));
        }
    };

    const FIXED_COLUMNS: ColumnDef[] = [
        { key: 'name', label: t('kbColTopic') },
        { key: 'status', label: t('kbColStatus') },
        { key: 'fileCount', label: t('kbListColSources'), center: true },
        { key: 'totalSizeBytes', label: t('colSize'), numeric: true, wideOnly: true },
        {
            key: 'activity', label: t('kbColUsage'), numeric: true,
            legend: (
                <span className="inline-flex items-center gap-1.5 text-xs font-normal text-on-surface-variant">
                    <span aria-hidden="true" className="size-1.5 rounded-full bg-primary" />Web
                    <span aria-hidden="true" className="size-1.5 rounded-full bg-tertiary" />API
                </span>
            ),
        },
        { key: 'lastActivity', label: t('kbColLastActive') },
    ];
    const OPTIONAL_COLUMNS: ColumnDef[] = [
        { key: 'chatCount', label: t('colChats'), numeric: true },
        { key: 'createdAt', label: t('colCreated') },
        { key: 'oldestFileAt', label: t('colOldestContent') },
        { key: 'staleShare', label: t('colStaleShare'), numeric: true },
        { key: 'lastSyncAt', label: t('colLastSync') },
        { key: 'ragasN24h', label: t('colRagas'), numeric: true },
    ];
    // An optional figure the settings search names shows while it does, whatever the picker says.
    const searched = (c: ColumnDef) => settingsSearch.filtering && c.label.toLocaleLowerCase().includes(settingsSearch.query);
    const extraColumns = OPTIONAL_COLUMNS.filter((c) => optionalVisible[c.key] || searched(c));
    const extraKeys = extraColumns.map((c) => c.key).join(',');
    const columns = [...FIXED_COLUMNS, ...extraColumns];

    const staleDays = data?.staleDays ?? 180;
    // One optional figure's cell. Stable while language and the stale threshold are, so the
    // memoised rows keep their identity across unrelated state changes.
    const renderExtra = useCallback((r: KBOverviewRowLike, key: string): ExtraCell => {
        const row = r as KBRow;
        switch (key as SortKey) {
            case 'chatCount':
                return { content: row.chatCount, numeric: true };
            case 'createdAt':
                return { content: formatRelative(row.createdAt, language), title: row.createdAt };
            case 'oldestFileAt':
                return { content: formatRelative(row.oldestFileAt, language), title: row.oldestFileAt };
            case 'staleShare':
                return {
                    content: row.staleShare != null ? `${Math.round(row.staleShare * 100)}%` : '—',
                    numeric: true,
                    title: `${row.staleFileCount ?? 0}/${row.fileCount} > ${staleDays}d`,
                };
            case 'lastSyncAt':
                return { content: <SyncCell row={row} t={t} language={language} />, title: syncTooltip(row, t) };
            case 'ragasN24h':
                return { content: formatRagasCell(row), numeric: true, title: t('colRagasTooltip') };
            default:
                return { content: null };
        }
    }, [language, staleDays, t]);

    const rowsById = useMemo(() => new Map((data?.rows ?? []).map((r) => [r.id, r])), [data]);
    const onAction = useCallback((action: RowAction, id: string) => {
        const row = rowsById.get(id);
        if (!row) return;
        setActionError(null);
        switch (action) {
            case 'edit': setEditingId(id); break;
            case 'rag': onOpenRagSettings?.({ id, name: row.name }); break;
            case 'publish': setPublishTarget(row); break;
            case 'transfer': setTransferTarget(row); break;
            case 'delete': setDeleteTarget(row); break;
        }
    }, [rowsById, onOpenRagSettings]);

    // What the ⋯ menu offers for a row. „Bearbeiten" and „RAG-Settings": system admins, on global
    // and shared topics and their own (kbaccess.SystemAdminMayOperate) — somebody else's topic
    // nobody shares stays private. Publish: private topics only (the endpoint answers 409
    // otherwise; the way back lives in „Globale Themen"). Transfer and delete: superadmins.
    const allowedFor = (row: KBRow): string => {
        const out: RowAction[] = [];
        const operable = isSystemAdmin && (row.isGlobal || !!row.shared || (!!user && row.ownerId === user.id));
        if (operable) out.push('edit');
        if (operable && onOpenRagSettings) out.push('rag');
        if (isSystemAdmin && !row.isGlobal) out.push('publish');
        if (canManage && !row.isGlobal) out.push('transfer');
        if (canManage) out.push('delete');
        return out.join(',');
    };

    const sortLabel = (key: SortKey) => [...FIXED_COLUMNS, ...OPTIONAL_COLUMNS, { key: 'ownerName' as SortKey, label: t('colOwner') }]
        .find((c) => c.key === key)?.label ?? key;
    const sortOptions: SortKey[] = ['name', 'ownerName', 'status', 'fileCount', 'totalSizeBytes', 'activity', 'lastActivity'];

    const filterOptions = [
        { value: 'all', label: t('kbFilterAll'), count: counts.all },
        { value: 'shared', label: t('kbFilterShared'), count: counts.shared },
        { value: 'global', label: t('kbFilterGlobal'), count: counts.global },
        { value: 'problems', label: t('kbFilterProblems'), count: counts.problems },
    ];

    const changeFilter = (next: string) => { setFilter(next as Filter); setPage(1); };

    const firstShown = sortedRows.length === 0 ? 0 : (currentPage - 1) * pageSize + 1;
    const lastShown = Math.min(currentPage * pageSize, sortedRows.length);

    return (
        // No page title of its own: the admin console's section heading names it (as on „Globale Themen").
        <Stack gap="md" className="@container/kbo">
            <TitleActions slot={titleSlot}>
                <div className="flex items-center gap-2">
                    <Checkbox id={autoRefreshId} checked={autoRefresh} onCheckedChange={(next) => setAutoRefresh(next === true)} />
                    <Label htmlFor={autoRefreshId} className="cursor-pointer whitespace-nowrap">{t('kbAutoRefresh')}</Label>
                </div>
                <IconAction label={t('refresh')} variant="outline" onClick={fetchData} disabled={refreshing}>
                    {refreshing ? <Spinner size="sm" label={t('loading')} /> : <RefreshCw size={16} aria-hidden="true" />}
                </IconAction>
            </TitleActions>
            {error && (
                <Alert tone="error" live="assertive">
                    <AlertDescription>{error}</AlertDescription>
                </Alert>
            )}
            {problemCount > 0 && filter !== 'problems' && (
                <Alert tone="warning" layout="row" icon={<AlertTriangle />}>
                    <AlertDescription>
                        {t(isMobile ? 'kbProblemsNoticeShort' : 'kbProblemsNotice')
                            .replace('{n}', String(problemCount))
                            .replace('{total}', String(data?.rows.length ?? 0))}
                    </AlertDescription>
                    <AlertAction>
                        <Button variant="ghost" size="sm" className="font-semibold" onClick={() => changeFilter('problems')}>{t('kbProblemsShowOnly')}</Button>
                    </AlertAction>
                </Alert>
            )}
            {/* One row, as in „Globale Themen": search and the filter chips, sort and figures at its end; it wraps on a narrow pane. */}
            <div className="flex flex-wrap items-center gap-3">
                {/* The DS Input fills its parent: this box sets its width. */}
                <div className="w-full @[44rem]/kbo:w-72">
                    <Input
                        type="search"
                        value={search}
                        onChange={(e) => { setSearch(e.target.value); setPage(1); }}
                        placeholder={t('kbOverviewSearchPlaceholder')}
                        aria-label={t('kbOverviewSearchPlaceholder')}
                        leadingIcon={<Search size={16} />}
                        className={COMPACT_INPUT}
                    />
                </div>
                <FilterChips aria-label={t('kbFilterLabel')} options={filterOptions} value={filter} onValueChange={changeFilter} />
                <div className="ml-auto flex items-center gap-2">
                    <FilterMenu
                        label={t('kbSortBy')}
                        showValue
                        options={sortOptions.map((k) => ({ value: k, label: sortLabel(k) }))}
                        value={sortOptions.includes(sortKey) ? sortKey : 'name'}
                        defaultValue="name"
                        onChange={(v) => { setPage(1); setSortKey(v as SortKey); setSortAsc(defaultAsc(v as SortKey)); }}
                    />
                    {!isMobile && (
                        <Popover>
                            <PopoverTrigger asChild>
                                <Button variant="outline" size="sm">
                                    {t('kbMetricsToggle')} <ChevronDown size={16} aria-hidden="true" />
                                </Button>
                            </PopoverTrigger>
                            <PopoverContent align="end" className="w-auto min-w-[180px] p-2">
                                <Stack gap="sm">
                                    {OPTIONAL_COLUMNS.map((c) => (
                                        <div key={c.key} className="flex items-center gap-2">
                                            <Checkbox
                                                id={`${columnIdPrefix}-${c.key}`}
                                                checked={!!optionalVisible[c.key]}
                                                onCheckedChange={(next) => setOptionalVisible((prev) => ({ ...prev, [c.key]: next === true }))}
                                            />
                                            <Label htmlFor={`${columnIdPrefix}-${c.key}`} className="cursor-pointer">{c.label}</Label>
                                        </div>
                                    ))}
                                </Stack>
                            </PopoverContent>
                        </Popover>
                    )}
                </div>
            </div>
            {loading && (
                <div className="flex items-center gap-2 text-on-surface-variant">
                    <Spinner size="sm" label={t('loading')} />
                    <span aria-hidden="true">{t('loading')}</span>
                </div>
            )}

            {!loading && data && (isMobile ? (
                pageRows.length === 0
                    ? <p className="text-on-surface-variant">{t('kbNoKnowledgeBases')}</p>
                    : (
                        <ul className="m-0 flex list-none flex-col gap-2 p-0" aria-label={t('adminTabKbOverview')}>
                            {pageRows.map((row) => (
                                <KbOverviewCard
                                    key={row.id}
                                    row={row}
                                    sizeLabel={formatBytes(row.totalSizeBytes)}
                                    lastActivity={formatRelative(mergedActivityIso(row), language)}
                                    allowed={allowedFor(row)}
                                    onAction={onAction}
                                    showActions={showActions}
                                    t={t}
                                />
                            ))}
                        </ul>
                    )
            ) : (
                <Table>
                    <TableHeader>
                        <TableRow className="hover:bg-transparent">
                            {columns.map((c) => (
                                <TableHead
                                    key={c.key}
                                    wrap="words"
                                    aria-sort={sortKey === c.key ? (sortAsc ? 'ascending' : 'descending') : undefined}
                                    className={cn('whitespace-nowrap', c.numeric ? 'text-right' : c.center ? 'text-center' : 'text-left', c.wideOnly && NARROW_HIDDEN)}
                                >
                                    {/* The header's name is a button: it is what the keyboard reaches and activates to sort. */}
                                    <Button type="button" variant="ghost" size="sm" className="h-auto gap-1 p-0 font-medium text-on-surface hover:bg-transparent" onClick={() => sortBy(c.key)}>
                                        {c.label}
                                        {sortKey === c.key
                                            ? (sortAsc ? <ChevronUp size={14} aria-hidden="true" /> : <ChevronDown size={14} aria-hidden="true" />)
                                            : <ChevronsUpDown size={14} aria-hidden="true" className="text-outline" />}
                                    </Button>
                                    {c.legend ? <div>{c.legend}</div> : null}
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
                        {pageRows.map((row) => (
                            <KbOverviewTableRow
                                key={row.id}
                                row={row}
                                sizeLabel={formatBytes(row.totalSizeBytes)}
                                lastActivity={formatRelative(mergedActivityIso(row), language)}
                                extraKeys={extraKeys}
                                renderExtra={renderExtra}
                                allowed={allowedFor(row)}
                                onAction={onAction}
                                showActions={showActions}
                                t={t}
                            />
                        ))}
                        {pageRows.length === 0 && (
                            <TableRow>
                                <TableCell colSpan={columns.length + (showActions ? 1 : 0)}>{t('kbNoKnowledgeBases')}</TableCell>
                            </TableRow>
                        )}
                    </TableBody>
                </Table>
            ))}

            {!loading && data && sortedRows.length > 0 && (
                <nav aria-label={t('kbPagination')} className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex items-center gap-3 text-sm text-on-surface-variant">
                        <span>
                            {t('kbPageRange')
                                .replace('{from}', String(firstShown))
                                .replace('{to}', String(lastShown))
                                .replace('{total}', String(sortedRows.length))}
                        </span>
                        {!isMobile && (
                            <span className="flex items-center gap-2">
                                <label htmlFor={pageSizeId}>{t('kbPageSize')}</label>
                                <select
                                    id={pageSizeId}
                                    value={pageSize}
                                    onChange={(e) => { setPageSize(Number(e.target.value)); setPage(1); }}
                                    className={cn(fieldVariants(), 'h-9 w-20 px-2')}
                                >
                                    {PAGE_SIZES.map((n) => <option key={n} value={n}>{n}</option>)}
                                </select>
                            </span>
                        )}
                    </div>
                    {pageCount > 1 && (
                        <div className="flex items-center gap-1">
                            <IconAction label={t('kbPagePrev')} variant="outline" size="icon" disabled={currentPage <= 1} onClick={() => setPage(currentPage - 1)}>
                                <ChevronLeft size={16} aria-hidden="true" />
                            </IconAction>
                            {isMobile
                                ? <span className="px-2 text-sm text-on-surface-variant">{t('kbPageOf').replace('{page}', String(currentPage)).replace('{count}', String(pageCount))}</span>
                                : pageWindow(currentPage, pageCount).map((p, i) => (p === null
                                    ? <span key={`gap-${i}`} aria-hidden="true" className="px-1 text-on-surface-variant">…</span>
                                    : (
                                        <Button
                                            key={p}
                                            size="sm"
                                            variant={p === currentPage ? 'default' : 'ghost'}
                                            aria-current={p === currentPage ? 'page' : undefined}
                                            aria-label={t('kbPageN').replace('{page}', String(p))}
                                            onClick={() => setPage(p)}
                                            className="min-w-9 tabular-nums"
                                        >
                                            {p}
                                        </Button>
                                    )))}
                            <IconAction label={t('kbPageNext')} variant="outline" size="icon" disabled={currentPage >= pageCount} onClick={() => setPage(currentPage + 1)}>
                                <ChevronRight size={16} aria-hidden="true" />
                            </IconAction>
                        </div>
                    )}
                </nav>
            )}

            {editingId && (
                <AdminKbSettingsDialog
                    kbId={editingId}
                    onClose={() => { setEditingId(null); void fetchData(); }}
                />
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
        </Stack>
    );
}

type KBOverviewRowLike = Parameters<React.ComponentProps<typeof KbOverviewTableRow>['renderExtra']>[0];

/**
 * The „Letzte Synchronisierung" figure: with a per-kind breakdown, the WORST kind (never
 * succeeded beats currently failing beats healthy), so one healthy RSS feed cannot hide a
 * git/Confluence source that has never synced; else the aggregate.
 */
function SyncCell({ row, t, language }: { row: KBRow; t: (key: string) => string; language: Parameters<typeof formatRelative>[1] }) {
    const worst = worstSyncKind(row);
    const icon = (title: string) => (
        <span data-testid="kb-sync-failing-badge" title={title} className="mr-1 inline-flex align-middle text-error">
            <AlertTriangle size={14} aria-hidden="true" />
        </span>
    );
    if (worst) {
        const neverSucceeded = !worst.syncSucceeded;
        return (
            <>
                {(neverSucceeded || worst.syncFailing) && icon(neverSucceeded ? t('syncNeverSucceeded') : t('kbSyncFailing'))}
                {syncKindLabel(t, worst.kind)}: {worst.lastSyncAt ? formatRelative(worst.lastSyncAt, language) : '—'}
            </>
        );
    }
    if (!row.lastSyncAt) return <>—</>;
    // syncSucceeded=false means the time is only the last ATTEMPT: flagged like a failing streak.
    const failing = row.syncFailing || row.syncSucceeded === false;
    return <>{failing && icon(t('kbSyncFailing'))}{formatRelative(row.lastSyncAt, language)}</>;
}

/** The refresh controls: on the console's section title row when it offers one, else above the list. */
function TitleActions({ slot, children }: { slot?: HTMLElement | null; children: ReactNode }) {
    return slot
        ? createPortal(children, slot)
        : <div className="flex items-center justify-end gap-3">{children}</div>;
}
