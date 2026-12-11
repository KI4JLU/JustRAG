import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Check, FileText, Users } from 'lucide-react';
import {
    Badge, Button, Card, cardNeutralAccent, CardBand, CardContent, CardDescription, CardFooter, CardHairline,
    CardMeta, CardTitle, Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle, Grid, Skeleton, Stack,
} from '@ki4jlu/design-system';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useKbSearch } from '../../contexts/KbSearchContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import { FILTER_ALL, FILTER_JOINED } from '../../hooks/useTopicFilters';
import type { KbCatalogEntry, KbCategory, KbRole } from '../../types';
import { CategoryPill } from './CategoryPill';
import { TopicJoinDialog } from './TopicJoinDialog';
import { adminNames } from './topicPeople';
import { ageInDays, formatDate, formatRelativeCoarse } from '../../utils/dates';
import { categoryDotColor } from '../kbSettings/assistant/startPageModel';

interface KbCatalogPanelProps {
    /** Re-reads the catalog when it changes (a topic was edited in the admin console). */
    revision?: number;
    onJoinTopic: (id: string) => Promise<KbRole | null>;
    onOpenKb: (id: string) => void;
    topicFilter?: string;
    /** Cards or one row per topic — the page's Karten/Liste switch. */
    viewMode?: 'card' | 'list';
}

type KbViewMode = NonNullable<KbCatalogPanelProps['viewMode']>;

/** The list view's columns: name (elastic), size, „Stand", joined. Below `md` size and date drop out. */
const CATALOG_ROW_COLUMNS =
    'grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 md:grid-cols-[minmax(0,1fr)_7.5rem_8.5rem_8rem] [&>*:nth-child(2)]:max-md:hidden [&>*:nth-child(3)]:max-md:hidden';

/** Below this age a topic counts as fresh (green dot). */
const FRESH_DAYS = 90;
/** From this age on a topic counts as stale (orange dot) — the default of `kb_stale_days`. */
const STALE_DAYS = 180;

/** „vor 5 Wochen" with a dot for how current the topic is; the date itself in the tooltip. */
function Freshness({ asOf }: { asOf?: string | null }) {
    const { t, language } = useTheme();
    const lang = language === 'de' ? 'de' : 'en';
    const age = ageInDays(asOf);
    if (Number.isNaN(age)) return null;
    const dot = age < FRESH_DAYS ? 'bg-success' : age >= STALE_DAYS ? 'bg-warning' : 'bg-outline';
    return (
        <span className="inline-flex items-center gap-1.5 whitespace-nowrap" title={t('topicUpdatedAt').replace('{date}', formatDate(asOf ?? undefined, lang))}>
            <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${dot}`} />
            {formatRelativeCoarse(asOf ?? undefined, lang)}
        </span>
    );
}

const SEARCH_DEBOUNCE_MS = 250;

/** How many cards the grid shows before the "show more" button takes over. */
const INITIAL_VISIBLE = 8;
/** How many more cards one "show more" adds: rendering stays bounded per click. */
const SHOW_MORE_STEP = 24;
/** Entries per server page (GET /api/kb/catalog limit/offset). */
const PAGE_SIZE = 48;

type CatalogChange = Partial<Pick<KbCatalogEntry, 'joined' | 'myRole' | 'canOpen'>>;

interface CatalogPage {
    /** The filters the entries were fetched for; other filters show nothing of them. */
    key: string;
    entries: KbCatalogEntry[];
    /** X-Total-Count; null when the server sent none (the page size decides then). */
    total: number | null;
    /** The last page came back full, so the server may have more. */
    lastFull: boolean;
    /**
     * Rows the server has sent for these filters: the next page's offset.
     * Not entries.length — a row that shows up twice (the list shifted
     * between two pages) is kept once but still moved the server along.
     */
    offset: number;
    /** A page came back empty: nothing more to fetch, whatever the total said. */
    exhausted: boolean;
    /** The first page failed: the panel offers a retry, not the empty shelf. */
    failed?: boolean;
}

/** The page's filters as GET /api/kb/catalog parameters. */
function catalogParams(query: string, category: string | null, joinedOnly: boolean, offset: number) {
    const params = new URLSearchParams();
    if (query.trim()) params.set('q', query.trim());
    if (category) params.append('category', category);
    if (joinedOnly) params.set('joined', 'true');
    params.set('limit', String(PAGE_SIZE));
    if (offset > 0) params.set('offset', String(offset));
    return params;
}

function readTotal(headers: unknown): number | null {
    const raw = (headers as Record<string, unknown> | undefined)?.['x-total-count'];
    const n = typeof raw === 'string' ? Number.parseInt(raw, 10) : Number.NaN;
    return Number.isFinite(n) ? n : null;
}

interface CatalogItemProps {
    entry: KbCatalogEntry;
    category: KbCategory | undefined;
    viewMode: KbViewMode;
    onOpen: (entry: KbCatalogEntry) => void;
}

/** One topic of the catalog. Memoised: opening a dialog or loading the next page re-renders no card. */
const CatalogItem = memo(function CatalogItem({ entry, category, viewMode, onOpen }: CatalogItemProps) {
    const { t, language } = useTheme();
    const accentColor = category ? categoryDotColor(category) : undefined;
    const open = () => onOpen(entry);
    const cardClick = (event: React.MouseEvent) => {
        if (!(event.target as Element).closest('button')) open();
    };
    const nameButton = (
        <button
            type="button"
            className="text-button home-view__kb-name-btn"
            aria-label={`${t('openKb')}: ${entry.name}`}
            onClick={open}
        >
            {entry.name}
        </button>
    );
    const joinedBadge = entry.joined && (
        <Badge tone="success"><Check size={12} aria-hidden="true" />{t('topicJoined')}</Badge>
    );
    const documents = entry.fileCount !== undefined && (
        <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <FileText size={12} aria-hidden="true" />
            {entry.fileCount === 1 ? t('asstOneDocument') : t('asstNDocuments').replace('{n}', String(entry.fileCount))}
        </span>
    );
    const members = entry.memberCount !== undefined && (
        <span className="inline-flex items-center gap-1 whitespace-nowrap">
            <Users size={12} aria-hidden="true" />
            {entry.memberCount === 1 ? t('topicOneMember') : t('topicNMembers').replace('{n}', entry.memberCount.toLocaleString(language))}
        </span>
    );
    if (viewMode === 'list') {
        return (
            <li className="min-w-0">
                <Card
                    interactive
                    accent
                    tint={!!category}
                    accentColor={accentColor ?? cardNeutralAccent}
                    data-testid="catalog-entry"
                    className={`${CATALOG_ROW_COLUMNS} cursor-pointer items-center py-3 pl-4 pr-3`}
                    role="presentation"
                    onClick={cardClick}
                >
                    <div className="flex min-w-0 flex-col items-start gap-1">
                        <span className="max-w-full truncate font-semibold text-on-surface">{nameButton}</span>
                        <CardMeta>{category && <CategoryPill category={category} small />}</CardMeta>
                    </div>
                    <div className="flex justify-end text-sm text-on-surface-variant">{documents}</div>
                    <span className="flex justify-end truncate text-sm text-on-surface-variant">
                        <Freshness asOf={entry.lastIngestedAt} />
                    </span>
                    {/* A fixed column, so the header's labels stand over every row's values. */}
                    <div className="flex justify-end">{joinedBadge}</div>
                </Card>
            </li>
        );
    }
    return (
        <li className="flex min-w-0">
            <Card
                interactive
                accentColor={accentColor}
                data-testid="catalog-entry"
                className="w-full cursor-pointer"
                role="presentation"
                onClick={cardClick}
            >
                <CardBand data-testid="catalog-band">
                    <CardTitle>{nameButton}</CardTitle>
                </CardBand>
                <CardHairline>{category && <CategoryPill category={category} onHairline />}</CardHairline>
                <CardContent>
                    {/* What the topic's start page shows: the own
                        description (or header text), else the default line. */}
                    <CardDescription className="line-clamp-2 leading-6 text-on-surface">{entry.description?.trim() || t('kbHeaderDefault')}</CardDescription>
                    {/* Who runs the topic: before joining, the person
                        deciding wants to know whose answers these are.
                        Its admins; a topic without any names its creator. */}
                    {(entry.admins?.length || entry.createdBy) && (
                        <p className="m-0 mt-2 text-sm text-on-surface-variant">
                            {t(entry.admins?.length ? 'topicAdministeredBy' : 'topicCreatedBy')}{' '}
                            <span className="font-medium text-on-surface">
                                {entry.admins?.length ? adminNames(entry.admins, t) : entry.createdBy}
                            </span>
                        </p>
                    )}
                </CardContent>
                {/* No button: the card itself opens the topic, or the
                    info dialog with „Beitreten" when not joined yet. */}
                <CardFooter>
                    <CardMeta className="gap-x-3 text-xs">
                        {documents}
                        {members}
                        <Freshness asOf={entry.lastIngestedAt} />
                    </CardMeta>
                    {joinedBadge && <span className="ms-auto">{joinedBadge}</span>}
                </CardFooter>
            </Card>
        </li>
    );
});

export default function KbCatalogPanel({ onJoinTopic, onOpenKb, topicFilter, viewMode = 'card', revision }: KbCatalogPanelProps) {
    const { t } = useTheme();
    const toast = useToast();
    const { catalogQuery: query } = useKbSearch();
    const [page, setPage] = useState<CatalogPage | null>(null);
    // Keep successful writes when a catalog query that started earlier completes.
    const [changes, setChanges] = useState<Record<string, CatalogChange>>({});
    const [categories, setCategories] = useState<KbCategory[]>([]);
    const [joining, setJoining] = useState<Set<string>>(new Set());
    const [loadingMore, setLoadingMore] = useState(false);
    // How many cards show for which filters; changed filters start with eight again.
    const [shown, setShown] = useState<{ key: string; count: number } | null>(null);
    // A topic not joined yet opens as an info dialog with „Beitreten", not as the topic.
    const [infoFor, setInfoFor] = useState<string | null>(null);
    // Bumped by „Erneut versuchen" after the first page failed.
    const [attempt, setAttempt] = useState(0);

    // GET /api/kb-categories is authentication-only (its /api/admin/ twin
    // serves the same list to the curation UI). It used to be fetched from the
    // admin route, which answered 403 for everybody else — so the filter tabs
    // were invisible to exactly the users the catalog exists for.
    useEffect(() => {
        axios.get(`${API_BASE_URL}/api/kb-categories`)
            .then(res => setCategories(Array.isArray(res.data) ? res.data : []))
            .catch(() => setCategories([]));
    }, []);

    /* A system category's chip filters on the server (`category=`), as the
       catalog's own tab strip did before the page's chip row took the system
       categories in (developer, 30.10.2026); „Beigetreten" filters on the
       server too (`joined=true`), so a page is a page of joined topics. Any
       other chip filters the loaded entries below. */
    const activeCategory = topicFilter && categories.some(c => c.id === topicFilter) ? topicFilter : null;
    const joinedOnly = topicFilter === FILTER_JOINED;
    const fetchKey = `${query.trim()}\n${activeCategory ?? ''}\n${joinedOnly}`;

    useEffect(() => {
        const controller = new AbortController();
        const handle = setTimeout(() => {
            axios.get<KbCatalogEntry[]>(`${API_BASE_URL}/api/kb/catalog?${catalogParams(query, activeCategory, joinedOnly, 0)}`, { signal: controller.signal })
                .then(res => {
                    if (controller.signal.aborted) return;
                    const entries = Array.isArray(res.data) ? res.data : [];
                    setPage({
                        key: fetchKey, entries, total: readTotal(res.headers), lastFull: entries.length >= PAGE_SIZE,
                        offset: entries.length, exhausted: entries.length === 0,
                    });
                })
                .catch(() => {
                    if (!controller.signal.aborted) {
                        setPage({ key: fetchKey, entries: [], total: 0, lastFull: false, offset: 0, exhausted: true, failed: true });
                    }
                });
        }, SEARCH_DEBOUNCE_MS);
        return () => {
            clearTimeout(handle);
            controller.abort();
        };
    }, [query, activeCategory, joinedOnly, fetchKey, revision, attempt]);

    const current = page?.key === fetchKey ? page : null;
    const loading = !current;
    const failed = current?.failed === true;
    const filterKey = `${topicFilter ?? FILTER_ALL}\n${query}`;
    const visibleCount = shown?.key === filterKey ? shown.count : INITIAL_VISIBLE;

    // Whether the server applies the whole filter; otherwise a chip filters the loaded entries.
    const serverFilters = joinedOnly || !topicFilter || topicFilter === FILTER_ALL || !!activeCategory;
    // Unchanged entries keep their identity, so their memoised cards skip re-rendering.
    const filtered = useMemo(() => {
        const merged = (current?.entries ?? []).map(entry => (changes[entry.id] ? { ...entry, ...changes[entry.id] } : entry));
        if (serverFilters || !topicFilter) return merged;
        return merged.filter(entry => entry.categoryIds.includes(topicFilter));
    }, [current, changes, serverFilters, topicFilter]);
    const categoryById = useMemo(() => new Map(categories.map(c => [c.id, c])), [categories]);
    const categoryOf = useCallback(
        (entry: KbCatalogEntry) => entry.categoryIds.map(id => categoryById.get(id)).find(Boolean),
        [categoryById],
    );

    // Entries the server has not sent yet: by its total, else by a full last
    // page — never after an empty page, which a shrunken list can answer
    // while the total still promises more.
    const serverHasMore = !!current && !current.exhausted
        && (current.total !== null ? current.offset < current.total : current.lastFull);
    const knownTotal = current && !current.exhausted ? current.total : null;
    const visible = filtered.slice(0, visibleCount);
    // How many cards are left to show, or null when nobody knows: the total
    // counts while the server has more and filters the list itself; after its
    // last page the loaded unique cards do — an overlapping last page leaves
    // fewer of them than the total promised. A chip filtering the loaded
    // entries while the server has more leaves the count open.
    const remaining = !serverHasMore
        ? filtered.length - visible.length
        : knownTotal !== null && serverFilters ? knownTotal - visible.length : null;
    const hasMore = remaining === null || remaining > 0;
    const showMoreLabel = remaining === null
        ? t('catalogShowMoreOpen')
        : t('catalogShowMore').replace('{n}', String(Math.min(SHOW_MORE_STEP, remaining)));

    const showMore = async () => {
        const target = visibleCount + SHOW_MORE_STEP;
        const before = visibleCount;
        setShown({ key: filterKey, count: target });
        // The loaded entries a chip leaves over decide, not all loaded ones.
        if (!current || target <= filtered.length || !serverHasMore || loadingMore) return;
        setLoadingMore(true);
        try {
            const res = await axios.get<KbCatalogEntry[]>(
                `${API_BASE_URL}/api/kb/catalog?${catalogParams(query, activeCategory, joinedOnly, current.offset)}`,
            );
            const more = Array.isArray(res.data) ? res.data : [];
            setPage(prev => {
                if (!prev || prev.key !== current.key) return prev;
                const known = new Set(prev.entries.map(e => e.id));
                return {
                    ...prev,
                    entries: [...prev.entries, ...more.filter(e => !known.has(e.id))],
                    total: readTotal(res.headers) ?? prev.total,
                    lastFull: more.length >= PAGE_SIZE,
                    offset: prev.offset + more.length,
                    exhausted: more.length === 0,
                };
            });
        } catch (err) {
            // The paging state stays as it was, so the next click asks for the
            // same page again; the cards shown go back to before the click.
            setShown(prev => (prev?.key === filterKey && prev.count === target ? { key: filterKey, count: before } : prev));
            toast.error(userErrorMessage(err, t));
        } finally {
            setLoadingMore(false);
        }
    };

    const join = async (entry: KbCatalogEntry): Promise<boolean> => {
        setJoining(prev => new Set(prev).add(entry.id));
        try {
            const role = await onJoinTopic(entry.id);
            // role is the effective role (a system admin's admin above their
            // row); the row a join writes is view unless one existed.
            if (role) setChanges(prev => ({ ...prev, [entry.id]: { ...prev[entry.id], joined: true, myRole: entry.myRole ?? 'view', canOpen: true } }));
            return role !== null;
        } finally {
            setJoining(prev => new Set([...prev].filter(id => id !== entry.id)));
        }
    };

    // Stable for the memoised cards, whatever the parent passes.
    const onOpenKbRef = useRef(onOpenKb);
    useEffect(() => { onOpenKbRef.current = onOpenKb; }, [onOpenKb]);
    /* A member opens the topic; anyone else — system admins and superadmins
       included, who join like everyone else — gets the info dialog with
       „Beitreten" first. */
    const openEntry = useCallback((entry: KbCatalogEntry) => {
        if (entry.joined) onOpenKbRef.current(entry.id);
        else setInfoFor(entry.id);
    }, []);

    const infoEntry = infoFor ? filtered.find(entry => entry.id === infoFor) ?? null : null;
    const joinFromInfo = async () => {
        if (!infoEntry) return;
        if (await join(infoEntry)) {
            setInfoFor(null);
            onOpenKb(infoEntry.id);
        }
    };

    return (
        <Stack aria-busy={loading || loadingMore}>
            {viewMode === 'list' && (loading || filtered.length > 0) && (
                <div aria-hidden="true" className={`${CATALOG_ROW_COLUMNS} border-l-4 border-transparent pl-4 pr-3 text-xs font-medium text-on-surface-variant`}>
                    <span>{t('kbListColTopic')}</span>
                    <span className="text-right">{t('kbListColSources')}</span>
                    <span className="text-right">{t('kbListColAsOf')}</span>
                    <span />
                </div>
            )}
            {loading ? (
                <Grid cols={viewMode === 'list' ? 1 : 'pair'} gap={viewMode === 'list' ? 'sm' : 'lg'}>
                    {Array.from({ length: 4 }, (_, i) => viewMode === 'list' ? (
                        <Card accent key={i} className={`${CATALOG_ROW_COLUMNS} items-center py-3 pl-4 pr-3`}>
                            <Skeleton className="h-8 w-2/3" />
                            <Skeleton className="h-5" />
                            <Skeleton className="h-5" />
                            <Skeleton className="h-8" />
                        </Card>
                    ) : (
                        <Card key={i}>
                            <CardBand><Skeleton className="h-10 w-2/3" /><Skeleton className="size-10" /></CardBand>
                            <CardHairline />
                            <CardContent><Skeleton className="h-6" /></CardContent>
                            <CardFooter><Skeleton className="h-8 w-1/2" /></CardFooter>
                        </Card>
                    ))}
                </Grid>
            ) : failed ? (
                <Empty size="sm">
                    <EmptyHeader>
                        <EmptyTitle>{t('topicsLoadFailedTitle')}</EmptyTitle>
                        <EmptyDescription>{t('topicsLoadFailedBody')}</EmptyDescription>
                    </EmptyHeader>
                    <EmptyContent>
                        <Button type="button" variant="outline" onClick={() => { setPage(null); setAttempt(n => n + 1); }}>
                            {t('topicsLoadRetry')}
                        </Button>
                    </EmptyContent>
                </Empty>
            ) : filtered.length === 0 && !serverHasMore ? (
                <Empty size="sm">
                    <EmptyHeader>
                        <EmptyTitle>{t(topicFilter && topicFilter !== FILTER_ALL ? 'topicsFilterEmptyTitle' : 'catalogEmptyTitle')}</EmptyTitle>
                        <EmptyDescription>{t(topicFilter && topicFilter !== FILTER_ALL ? 'topicsFilterEmptyBody' : 'catalogEmptyBody')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            ) : (
                <>
                    {/* Cards: two columns at most, the title and description want
                        the width (developer mockup) — and only once each card
                        gets enough of it for its facts row on one line
                        (`pair`: by the container, not the viewport); narrower,
                        one card across the whole width. List: one row per topic. */}
                    <Grid asChild cols={viewMode === 'list' ? 1 : 'pair'} gap={viewMode === 'list' ? 'sm' : 'lg'}>
                      <ul className="m-0 list-none p-0">
                        {visible.map(entry => (
                            <CatalogItem key={entry.id} entry={entry} category={categoryOf(entry)} viewMode={viewMode} onOpen={openEntry} />
                        ))}
                      </ul>
                    </Grid>
                    {hasMore && (
                        <Stack align="center">
                            <Button variant="outline" type="button" disabled={loadingMore} onClick={() => void showMore()}>
                                {showMoreLabel}
                            </Button>
                        </Stack>
                    )}
                    {!hasMore && visibleCount > INITIAL_VISIBLE && filtered.length > INITIAL_VISIBLE && (
                        <Stack align="center">
                            <Button variant="outline" type="button" onClick={() => setShown(null)}>
                                {t('catalogShowLess')}
                            </Button>
                        </Stack>
                    )}
                </>
            )}
            <TopicJoinDialog
                entry={infoEntry}
                category={infoEntry ? categoryOf(infoEntry) ?? null : null}
                busy={infoEntry ? joining.has(infoEntry.id) : false}
                onJoin={() => void joinFromInfo()}
                onClose={() => setInfoFor(null)}
            />
        </Stack>
    );
}
