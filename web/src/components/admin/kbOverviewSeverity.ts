/* The data model of a row in the admin „Themen-Übersicht" and its severity; kept out of
 * KbOverviewRows.tsx so that file only exports components (fast refresh). */

/** The figures a row shows, as the overview's response carries them (KBRow in the dashboard). */
export interface KbOverviewRowData {
    id: string;
    name: string;
    ownerName?: string;
    isGlobal: boolean;
    isPublished: boolean;
    shared?: boolean;
    fileCount: number;
    failedFileCount: number;
    processingFileCount: number;
    injectionFlagged?: number;
    webTurns: number;
    apiTurns: number;
}

export type Severity = 'error' | 'warning' | null;

/** The worst state of a topic's sources: a failed one beats one the screening flagged. */
export function severityOf(row: Pick<KbOverviewRowData, 'failedFileCount' | 'injectionFlagged'>): Severity {
    if (row.failedFileCount > 0) return 'error';
    if ((row.injectionFlagged ?? 0) > 0) return 'warning';
    return null;
}

/**
 * Hides a column while the list's container is under 44rem — the admin console's section pane is that
 * narrow on a window around 1280px. The size stays in the sort menu and on the phone cards.
 */
export const NARROW_HIDDEN = '@max-[44rem]/kbo:hidden';
