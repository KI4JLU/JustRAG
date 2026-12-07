import { memo, useCallback, useEffect, useId, useState } from 'react';
import { Alert, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemSkeleton, ItemTitle, Textarea } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchTechGroup, fetchTechSnapshot, saveTechGroup, type TechGroup, type TechReport, type TechStatus } from '../../../publication/techReports';
import { fill, formatDate } from '../../../publication/format';
import { openExternal } from '../../../utils/openExternal';
import { userErrorMessage } from '../../../utils/userErrors';
import { Choice } from '../../form/Choice';
import { ChatCopyDialog } from '../../publication/ChatCopyDialog';

/**
 * One technical report group: its status, note and issue link (the form) and
 * the reports in it. A group can collect any number of reports, so they come
 * a page at a time from the server („Mehr laden"), and the form keeps its own
 * state — typing a note re-renders the form only, never the report rows.
 */
export function TechReportDetail({ id, onClose, onSaved }: { id: string; onClose: () => void; onSaved: () => void }) {
    const { t } = useTheme();
    const [group, setGroup] = useState<TechGroup | null>(null);
    const [reports, setReports] = useState<TechReport[]>([]);
    const [nextCursor, setNextCursor] = useState<string | undefined>();
    const [loadingMore, setLoadingMore] = useState(false);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const [reportId, setReportId] = useState<string | null>(null);
    const loadCopy = useCallback((signal: AbortSignal) => fetchTechSnapshot(id, reportId!, signal), [id, reportId]);
    const form = useId();
    useEffect(() => {
        const abort = new AbortController();
        fetchTechGroup(id, abort.signal).then(value => {
            setGroup(value.group);
            setReports(value.reports);
            setNextCursor(value.nextCursor);
        }, err => {
            if (!abort.signal.aborted) setError(userErrorMessage(err, t, { fallbackKey: 'techLoadFailed' }));
        });
        return () => abort.abort();
    }, [id, t]);
    const loadMore = () => {
        if (!nextCursor) return;
        setLoadingMore(true);
        fetchTechGroup(id, new AbortController().signal, nextCursor).then(value => {
            setReports(prev => [...prev, ...value.reports]);
            setNextCursor(value.nextCursor);
        }, err => setError(userErrorMessage(err, t, { fallbackKey: 'techLoadFailed' })))
            .finally(() => setLoadingMore(false));
    };
    const save = useCallback(async (body: { status: TechStatus; note: string; issueUrl: string }) => {
        setError('');
        setBusy(true);
        try {
            await saveTechGroup(id, body);
            onSaved();
        } catch (err) {
            setError(userErrorMessage(err, t, { fallbackKey: 'techSaveFailed' }));
        } finally {
            setBusy(false);
        }
    }, [id, onSaved, t]);
    return (
        <Dialog open onOpenChange={open => { if (!open && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')} size="xl" scrollable>
                <DialogHeader>
                    <DialogTitle>{group ? t(`techKind_${group.kind}`) : t('techReport')}</DialogTitle>
                    {group && <DialogDescription>{[
                        fill(t('techReportedTimes'), { n: group.count }),
                        group.model || t('techUnknown'),
                        group.errorCode ? fill(t('techErrorCode'), { code: group.errorCode }) : null,
                    ].filter(Boolean).join(' · ')}</DialogDescription>}
                </DialogHeader>
                {error && <Alert tone="warning">{error}</Alert>}
                {!group && !error && <ItemGroup aria-busy="true"><ItemSkeleton lines={3} /><ItemSkeleton lines={2} /></ItemGroup>}
                {group && <>
                    <TechGroupForm formId={form} group={group} onSubmit={save} />
                    <ReportList reports={reports} onOpen={setReportId} />
                    {nextCursor && (
                        <Button variant="outline" className="self-start" onClick={loadMore} disabled={loadingMore}>{t('fbLoadMore')}</Button>
                    )}
                    {reportId && <ChatCopyDialog load={loadCopy} onClose={() => setReportId(null)} />}
                </>}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('close')}</Button>
                    {group && <Button form={form} type="submit" disabled={busy}>{t('save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The group's status, note and issue link. Owns its field state, so typing re-renders only this form. */
const TechGroupForm = memo(function TechGroupForm({ formId, group, onSubmit }: {
    formId: string;
    group: TechGroup;
    onSubmit: (body: { status: TechStatus; note: string; issueUrl: string }) => void;
}) {
    const { t } = useTheme();
    const [status, setStatus] = useState<TechStatus>(group.status);
    const [note, setNote] = useState(group.note ?? '');
    const [issueUrl, setIssueUrl] = useState(group.issueUrl ?? '');
    return (
        <form id={formId} onSubmit={event => { event.preventDefault(); onSubmit({ status, note, issueUrl }); }} className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <span id={`${formId}-status`}>{t('techStatus')}</span>
                <Choice id={`${formId}-status`} value={status} onChange={setStatus}
                    options={(['new', 'reviewing', 'resolved'] as const).map(s => [s, t(`techStatus_${s}`)] as const)} />
            </div>
            <label htmlFor={`${formId}-note`}>{t('techNote')}</label>
            <Textarea id={`${formId}-note`} value={note} maxLength={2000} onChange={event => setNote(event.target.value)} />
            <label htmlFor={`${formId}-issue`}>{t('techIssue')}</label>
            <Input id={`${formId}-issue`} type="url" maxLength={2048} value={issueUrl} onChange={event => setIssueUrl(event.target.value)} />
            {group.issueUrl && (
                <Button type="button" className="self-start" variant="link" onClick={() => openExternal(group.issueUrl!)}>
                    {t('techOpenIssue')}
                </Button>
            )}
        </form>
    );
});

/** The loaded reports; memoised with a stable onOpen, so only a new page renders new rows. */
const ReportList = memo(function ReportList({ reports, onOpen }: { reports: TechReport[]; onOpen: (id: string) => void }) {
    return (
        <ItemGroup variant="card" role="list">
            {reports.map(report => <ReportRow key={report.id} report={report} onOpen={onOpen} />)}
        </ItemGroup>
    );
});

const ReportRow = memo(function ReportRow({ report, onOpen }: { report: TechReport; onOpen: (id: string) => void }) {
    const { t, language } = useTheme();
    return (
        <Item role="listitem" className="[contain-intrinsic-size:auto_4rem] [content-visibility:auto]">
            <ItemContent>
                <ItemTitle>{report.comment || t('fbNoComment')}</ItemTitle>
                <ItemDescription>{[
                    report.reporterName || t('fbAnonymous'),
                    report.kbTitle || t('techPersonalChat'),
                    formatDate(report.reportedAt, language),
                    report.roleId ? fill(t('techRole'), { role: report.roleId }) : null,
                    report.durationMs != null
                        ? fill(t('techDuration'), { n: (report.durationMs / 1000).toLocaleString(language, { maximumFractionDigits: 1 }) })
                        : null,
                ].filter(Boolean).join(' · ')}</ItemDescription>
            </ItemContent>
            <ItemActions><Button variant="outline" size="sm" onClick={() => onOpen(report.id)}>{t('feedbackOpenCopy')}</Button></ItemActions>
        </Item>
    );
});
