import { useState, useEffect } from 'react';
import { Check, FileText, Users } from 'lucide-react';
import {
    Badge, Button, Card, cardNeutralAccent, CardBand, CardContent, CardDescription, CardFooter, CardHairline,
    CardMeta, CardTitle, Empty, EmptyDescription, EmptyHeader, EmptyTitle, Grid, Skeleton, Stack,
} from '@ki4jlu/design-system';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useKbSearch } from '../../contexts/KbSearchContext';
import { FILTER_ALL, FILTER_JOINED } from '../../hooks/useTopicFilters';
import type { KbCatalogEntry, KbCategory, KbRole } from '../../types';
import { CategoryPill } from './CategoryPill';
import { TopicJoinDialog } from './TopicJoinDialog';
import { adminNames } from './topicPeople';
import { ageInDays, formatDate, formatRelativeCoarse } from '../../utils/dates';
import { categoryDotColor } from '../kbSettings/assistant/startPageModel';

interface KbCatalogPanelProps {
    onJoinTopic: (id: string) => Promise<KbRole | null>;
    onOpenKb: (id: string) => void;
    topicFilter?: string;
    /** Cards or one row per topic — the page's Karten/Liste switch. */
    viewMode?: 'card' | 'list';
}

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

export default function KbCatalogPanel({ onJoinTopic, onOpenKb, topicFilter, viewMode = 'card' }: KbCatalogPanelProps) {
    const { t, language } = useTheme();
    const { catalogQuery: query } = useKbSearch();
    const [entries, setEntries] = useState<KbCatalogEntry[]>([]);
    // Keep successful writes when a catalog query that started earlier completes.
    const [changes, setChanges] = useState<Record<string, Partial<Pick<KbCatalogEntry, 'joined' | 'myRole'>>>>({});
    const [categories, setCategories] = useState<KbCategory[]>([]);
    const [joining, setJoining] = useState<Set<string>>(new Set());
    const [loading, setLoading] = useState(true);
    // A changed query or filter starts with the first eight results again.
    const [expandedFor, setExpandedFor] = useState<string | null>(null);
    // A topic not joined yet opens as an info dialog with „Beitreten", not as the topic.
    const [infoFor, setInfoFor] = useState<string | null>(null);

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
       categories in (developer, 30.10.2026); every other chip filters the
       response below. */
    const activeCategory = topicFilter && categories.some(c => c.id === topicFilter) ? topicFilter : null;

    useEffect(() => {
        const controller = new AbortController();
        const handle = setTimeout(() => {
            const params = new URLSearchParams();
            if (query.trim()) params.set('q', query.trim());
            if (activeCategory) params.append('category', activeCategory);
            axios.get<KbCatalogEntry[]>(`${API_BASE_URL}/api/kb/catalog?${params}`, { signal: controller.signal })
                .then(res => { if (!controller.signal.aborted) setEntries(res.data); })
                .catch(() => { if (!controller.signal.aborted) setEntries([]); })
                .finally(() => { if (!controller.signal.aborted) setLoading(false); });
        }, SEARCH_DEBOUNCE_MS);
        return () => {
            clearTimeout(handle);
            controller.abort();
        };
    }, [query, activeCategory]);

    const filterKey = `${topicFilter ?? FILTER_ALL}\n${query}`;
    const expanded = expandedFor === filterKey;

    const join = async (entry: KbCatalogEntry): Promise<boolean> => {
        setJoining(prev => new Set(prev).add(entry.id));
        try {
            const role = await onJoinTopic(entry.id);
            if (role) setChanges(prev => ({ ...prev, [entry.id]: { ...prev[entry.id], joined: true, myRole: role } }));
            return role !== null;
        } finally {
            setJoining(prev => new Set([...prev].filter(id => id !== entry.id)));
        }
    };

    const filtered = entries.map(entry => ({ ...entry, ...changes[entry.id] })).filter(entry => {
        if (topicFilter === FILTER_JOINED) return entry.joined;
        return !topicFilter || topicFilter === FILTER_ALL || entry.categoryIds.includes(topicFilter);
    });
    const infoEntry = infoFor ? filtered.find(entry => entry.id === infoFor) ?? null : null;
    const joinFromInfo = async () => {
        if (!infoEntry) return;
        if (await join(infoEntry)) {
            setInfoFor(null);
            onOpenKb(infoEntry.id);
        }
    };
    const visible = expanded ? filtered : filtered.slice(0, INITIAL_VISIBLE);
    const hidden = expanded ? 0 : filtered.length - visible.length;

    return (
        <Stack aria-busy={loading}>
            {viewMode === 'list' && (loading || filtered.length > 0) && (
                <div aria-hidden="true" className={`${CATALOG_ROW_COLUMNS} border-l-4 border-transparent pl-4 pr-3 text-xs font-medium text-on-surface-variant`}>
                    <span>{t('kbListColTopic')}</span>
                    <span className="text-right">{t('kbListColSources')}</span>
                    <span className="text-right">{t('kbListColAsOf')}</span>
                    <span />
                </div>
            )}
            {loading ? (
                <Grid cols={viewMode === 'list' ? 1 : 2} gap={viewMode === 'list' ? 'sm' : 'lg'}>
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
            ) : filtered.length === 0 ? (
                <Empty size="sm">
                    <EmptyHeader>
                        <EmptyTitle>{t(topicFilter && topicFilter !== FILTER_ALL ? 'topicsFilterEmptyTitle' : 'catalogEmptyTitle')}</EmptyTitle>
                        <EmptyDescription>{t(topicFilter && topicFilter !== FILTER_ALL ? 'topicsFilterEmptyBody' : 'catalogEmptyBody')}</EmptyDescription>
                    </EmptyHeader>
                </Empty>
            ) : (
                <>
                    {/* Cards: two columns at most, the title and description want
                        the width (developer mockup). List: one row per topic. */}
                    <Grid asChild cols={viewMode === 'list' ? 1 : 2} gap={viewMode === 'list' ? 'sm' : 'lg'}>
                      <ul className="m-0 list-none p-0">
                        {visible.map(entry => {
                            const category = categories.find(c => entry.categoryIds.includes(c.id));
                            const accentColor = category ? categoryDotColor(category) : undefined;
                            const open = () => (entry.joined ? onOpenKb(entry.id) : setInfoFor(entry.id));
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
                                    <li key={entry.id} className="min-w-0">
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
                                <li key={entry.id} className="flex min-w-0">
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
                        })}
                      </ul>
                    </Grid>
                    {hidden > 0 && (
                        <Stack align="center">
                            <Button variant="outline" type="button" onClick={() => setExpandedFor(filterKey)}>
                                {t('catalogShowMore').replace('{n}', String(hidden))}
                            </Button>
                        </Stack>
                    )}
                    {expanded && filtered.length > INITIAL_VISIBLE && (
                        <Stack align="center">
                            <Button variant="outline" type="button" onClick={() => setExpandedFor(null)}>
                                {t('catalogShowLess')}
                            </Button>
                        </Stack>
                    )}
                </>
            )}
            <TopicJoinDialog
                entry={infoEntry}
                category={infoEntry ? categories.find(c => infoEntry.categoryIds.includes(c.id)) ?? null : null}
                busy={infoEntry ? joining.has(infoEntry.id) : false}
                onJoin={() => void joinFromInfo()}
                onClose={() => setInfoFor(null)}
            />
        </Stack>
    );
}
