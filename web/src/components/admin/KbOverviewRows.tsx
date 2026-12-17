import { memo, useMemo } from 'react';
import { FileText, Globe, Loader, Lock, Pencil, ShieldAlert, SlidersHorizontal, Trash2, UserCog, Users, XCircle } from 'lucide-react';
import { ActionMenu, Badge, TableCell, TableRow, cn, type ActionMenuItem } from '@ki4jlu/design-system';

/* The rows of the admin „Themen-Übersicht" (KBOverviewDashboard): one table row per topic on a
 * wide screen, one card per topic on a phone. Both are memoised and take the topic, its
 * pre-built cells and stable callbacks, so a refresh that keeps a topic's figures re-renders
 * nothing of it, and the page renders one page of rows at a time (pagination), never the whole
 * list. */

import type { KbOverviewRowData } from './kbOverviewSeverity';
import { NARROW_HIDDEN, severityOf } from './kbOverviewSeverity';

export type { KbOverviewRowData } from './kbOverviewSeverity';

type Translate = (key: string) => string;

/** Lock, people or globe before the name: who can reach the topic at all. */
export function VisibilityIcon({ row, t }: { row: Pick<KbOverviewRowData, 'isGlobal' | 'shared'>; t: Translate }) {
    const label = row.isGlobal ? t('kbVisibilityGlobal') : row.shared ? t('kbVisibilityShared') : t('kbVisibilityPrivate');
    const Icon = row.isGlobal ? Globe : row.shared ? Users : Lock;
    return (
        <span
            role="img"
            aria-label={label}
            title={label}
            className={cn('inline-flex shrink-0', row.isGlobal || row.shared ? 'text-primary' : 'text-on-surface-variant')}
        >
            <Icon size={16} aria-hidden="true" />
        </span>
    );
}

/** The second line under the name: the owner, or for a public topic whether it is live. */
function subline(row: KbOverviewRowData, t: Translate): string {
    if (row.isGlobal) return row.isPublished ? t('kbVisibilityGlobal') : t('kbStagedBadge');
    return row.ownerName ?? '—';
}

/** Failed, flagged and in-progress sources as count chips; none of them: a dash. */
export function StatusChips({ row, t }: { row: KbOverviewRowData; t: Translate }) {
    const flagged = row.injectionFlagged ?? 0;
    if (row.failedFileCount === 0 && flagged === 0 && row.processingFileCount === 0) {
        return <span className="text-outline" aria-label={t('kbStatusOk')}>–</span>;
    }
    const chip = (n: number, tone: 'error' | 'warning' | 'info', icon: React.ReactNode, key: string) => {
        if (n <= 0) return null;
        const label = t(key).replace('{n}', String(n));
        return (
            <Badge tone={tone} title={label} aria-label={label} className="tabular-nums">
                {icon}{n}
            </Badge>
        );
    };
    return (
        <span className="inline-flex items-center gap-1">
            {chip(row.failedFileCount, 'error', <XCircle aria-hidden="true" />, 'kbStatusFailed')}
            {chip(flagged, 'warning', <ShieldAlert aria-hidden="true" />, 'kbStatusFlagged')}
            {chip(row.processingFileCount, 'info', <Loader aria-hidden="true" />, 'kbStatusProcessing')}
        </span>
    );
}

export function SourcesChip({ count, t }: { count: number; t: Translate }) {
    const label = t('kbSourcesCount').replace('{n}', String(count));
    return (
        <Badge tone="neutral" title={label} aria-label={label} className="tabular-nums">
            <FileText aria-hidden="true" />{count}
        </Badge>
    );
}

/** Web and API turns, stacked (desktop) or side by side (phone), each with its dot. */
export function UsagePair({ web, api, t, inline }: { web: number; api: number; t: Translate; inline?: boolean }) {
    const label = t('kbUsageLabel').replace('{web}', String(web)).replace('{api}', String(api));
    return (
        <span
            role="group"
            aria-label={label}
            className={cn('inline-flex tabular-nums text-on-surface', inline ? 'items-center gap-3' : 'flex-col items-end gap-0.5')}
        >
            <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="size-1.5 rounded-full bg-primary" />{web}</span>
            <span className="inline-flex items-center gap-1.5"><span aria-hidden="true" className="size-1.5 rounded-full bg-tertiary" />{api}</span>
        </span>
    );
}

/** The ⋯ menu. On a pointer device it shows on the row's hover or focus and while open. */
function RowMenu({ label, actions, hoverOnly }: { label: string; actions: ActionMenuItem[]; hoverOnly: boolean }) {
    if (actions.length === 0) return null;
    return (
        <span
            className={cn(
                'inline-flex',
                hoverOnly && '[@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:group-focus-within:opacity-100 has-[[aria-expanded=true]]:opacity-100',
            )}
        >
            <ActionMenu label={label} actions={actions} align="end" />
        </span>
    );
}

export interface ExtraCell {
    content: React.ReactNode;
    numeric?: boolean;
    title?: string;
}

/** What the ⋯ menu may offer for one topic, in menu order. */
export type RowAction = 'edit' | 'rag' | 'publish' | 'transfer' | 'delete';

/**
 * The ⋯ items for `allowed` (the actions joined by ","; a string, so the memoised row compares it
 * by value). „Bearbeiten" and „RAG-Settings" lead; publish and transfer follow; delete comes last.
 */
function buildActions(allowed: string, id: string, t: Translate, onAction: (action: RowAction, id: string) => void): ActionMenuItem[] {
    const has = new Set(allowed.split(',').filter(Boolean) as RowAction[]);
    const items: ActionMenuItem[] = [];
    if (has.has('edit')) items.push({ label: t('edit'), icon: <Pencil size={16} aria-hidden="true" />, onSelect: () => onAction('edit', id) });
    if (has.has('rag')) items.push({ label: t('kbAdvancedSettings'), icon: <SlidersHorizontal size={16} aria-hidden="true" />, opensPage: true, onSelect: () => onAction('rag', id) });
    if (has.has('publish')) items.push({ label: t('kbActionPublish'), icon: <Globe size={16} aria-hidden="true" />, separatorBefore: items.length > 0, onSelect: () => onAction('publish', id) });
    if (has.has('transfer')) items.push({ label: t('kbActionTransfer'), icon: <UserCog size={16} aria-hidden="true" />, separatorBefore: items.length > 0 && !has.has('publish'), onSelect: () => onAction('transfer', id) });
    if (has.has('delete')) items.push({ label: t('kbActionDelete'), icon: <Trash2 size={16} aria-hidden="true" />, destructive: true, separatorBefore: items.length > 0, onSelect: () => onAction('delete', id) });
    return items;
}

interface RowProps {
    row: KbOverviewRowData;
    sizeLabel: string;
    lastActivity: string;
    /** The optional figures („Kennzahlen") shown after the fixed cells, joined by ",". */
    extraKeys: string;
    /** One optional figure's cell; stable while the page's language and data are. */
    renderExtra: (row: KbOverviewRowData, key: string) => ExtraCell;
    /** The ⋯ actions this topic offers, joined by "," (see RowAction). */
    allowed: string;
    onAction: (action: RowAction, id: string) => void;
    showActions: boolean;
    t: Translate;
}

export const KbOverviewTableRow = memo(function KbOverviewTableRow({ row, sizeLabel, lastActivity, extraKeys, renderExtra, allowed, onAction, showActions, t }: RowProps) {
    const severity = severityOf(row);
    const actions = useMemo(() => buildActions(allowed, row.id, t, onAction), [allowed, row.id, t, onAction]);
    const extra = extraKeys ? extraKeys.split(',') : [];
    return (
        <TableRow className="group" accent={severity ?? undefined}>
            <TableCell
                wrap="words"
                // Takes the width the figures leave and truncates the name, so the table fits the
                // console's section pane; the full name is the title.
                className="w-full min-w-[10rem] max-w-0"
            >
                <div className="flex items-center gap-3">
                    <VisibilityIcon row={row} t={t} />
                    <div className="min-w-0">
                        <div className="truncate font-semibold text-on-surface" title={row.name}>{row.name}</div>
                        <div className="truncate text-xs text-on-surface-variant">{subline(row, t)}</div>
                    </div>
                </div>
            </TableCell>
            <TableCell className="whitespace-nowrap"><StatusChips row={row} t={t} /></TableCell>
            <TableCell className="whitespace-nowrap text-center"><SourcesChip count={row.fileCount} t={t} /></TableCell>
            <TableCell className={cn('whitespace-nowrap text-right tabular-nums', NARROW_HIDDEN)}>{sizeLabel}</TableCell>
            <TableCell className="whitespace-nowrap text-right"><UsagePair web={row.webTurns ?? 0} api={row.apiTurns ?? 0} t={t} /></TableCell>
            <TableCell className="whitespace-nowrap">{lastActivity}</TableCell>
            {extra.map((key) => {
                const c = renderExtra(row, key);
                return (
                    <TableCell key={key} className={cn('whitespace-nowrap', c.numeric ? 'text-right' : 'text-left')} title={c.title}>
                        {c.content}
                    </TableCell>
                );
            })}
            {showActions && (
                <TableCell className="w-12 text-right">
                    <RowMenu label={`${t('kbActions')}: ${row.name}`} actions={actions} hoverOnly />
                </TableCell>
            )}
        </TableRow>
    );
});

export const KbOverviewCard = memo(function KbOverviewCard({ row, sizeLabel, lastActivity, allowed, onAction, showActions, t }: Omit<RowProps, 'extraKeys' | 'renderExtra'>) {
    const severity = severityOf(row);
    const actions = useMemo(() => buildActions(allowed, row.id, t, onAction), [allowed, row.id, t, onAction]);
    const hasStatus = row.failedFileCount > 0 || (row.injectionFlagged ?? 0) > 0 || row.processingFileCount > 0;
    return (
        <li
            className={cn(
                'flex flex-col gap-2 rounded-[var(--ui-radius-card)] border border-l-[3px] border-outline-variant bg-surface-container-lowest py-3 pl-3.5 pr-1',
                severity === 'error' ? 'border-l-error' : severity === 'warning' ? 'border-l-warning' : undefined,
            )}
        >
            <div className="flex items-center gap-3">
                <VisibilityIcon row={row} t={t} />
                <div className="min-w-0 flex-1">
                    <div className="truncate font-semibold text-on-surface" title={row.name}>{row.name}</div>
                    <div className="truncate text-xs text-on-surface-variant">{subline(row, t)} · {lastActivity}</div>
                </div>
                {showActions && <RowMenu label={`${t('kbActions')}: ${row.name}`} actions={actions} hoverOnly={false} />}
            </div>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 pr-2.5 text-xs text-on-surface-variant">
                {hasStatus ? <StatusChips row={row} t={t} /> : null}
                <SourcesChip count={row.fileCount} t={t} />
                <span className="tabular-nums">{sizeLabel}</span>
                <span className="ml-auto"><UsagePair web={row.webTurns ?? 0} api={row.apiTurns ?? 0} t={t} inline /></span>
            </div>
        </li>
    );
});
