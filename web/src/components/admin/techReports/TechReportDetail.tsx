import { useCallback, useEffect, useId, useState } from 'react';
import { Alert, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemSkeleton, ItemTitle, Textarea } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchTechGroup, fetchTechSnapshot, saveTechGroup, type TechGroup, type TechReport, type TechStatus } from '../../../publication/techReports';
import { fill, formatDate } from '../../../publication/format';
import { openExternal } from '../../../utils/openExternal';
import { userErrorMessage } from '../../../utils/userErrors';
import { Choice } from '../../form/Choice';
import { ChatCopyDialog } from '../../publication/ChatCopyDialog';

export function TechReportDetail({ id, onClose, onSaved }: { id: string; onClose: () => void; onSaved: () => void }) {
    const { t, language } = useTheme();
    const [detail, setDetail] = useState<{ group: TechGroup; reports: TechReport[] } | null>(null);
    const [status, setStatus] = useState<TechStatus>('new');
    const [note, setNote] = useState('');
    const [issueUrl, setIssueUrl] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const [reportId, setReportId] = useState<string | null>(null);
    const loadCopy = useCallback((signal: AbortSignal) => fetchTechSnapshot(id, reportId!, signal), [id, reportId]);
    const form = useId();
    useEffect(() => {
        const abort = new AbortController();
        fetchTechGroup(id, abort.signal).then(value => {
            setDetail(value);
            setStatus(value.group.status);
            setNote(value.group.note ?? '');
            setIssueUrl(value.group.issueUrl ?? '');
        }, err => {
            if (!abort.signal.aborted) setError(userErrorMessage(err, t, { fallbackKey: 'techLoadFailed' }));
        });
        return () => abort.abort();
    }, [id, t]);
    const save = async () => {
        setError('');
        setBusy(true);
        try {
            await saveTechGroup(id, { status, note, issueUrl });
            onSaved();
        } catch (err) {
            setError(userErrorMessage(err, t, { fallbackKey: 'techSaveFailed' }));
        } finally {
            setBusy(false);
        }
    };
    return (
        <Dialog open onOpenChange={open => { if (!open && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')} size="xl" scrollable>
                <DialogHeader>
                    <DialogTitle>{detail ? t(`techKind_${detail.group.kind}`) : t('techReport')}</DialogTitle>
                    {detail && <DialogDescription>{[
                        fill(t('techReportedTimes'), { n: detail.group.count }),
                        detail.group.model || t('techUnknown'),
                        detail.group.errorCode ? fill(t('techErrorCode'), { code: detail.group.errorCode }) : null,
                    ].filter(Boolean).join(' · ')}</DialogDescription>}
                </DialogHeader>
                {error && <Alert tone="warning">{error}</Alert>}
                {!detail && !error && <ItemGroup aria-busy="true"><ItemSkeleton lines={3} /><ItemSkeleton lines={2} /></ItemGroup>}
                {detail && <>
                    <form id={form} onSubmit={event => { event.preventDefault(); void save(); }} className="flex flex-col gap-3">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <span id={`${form}-status`}>{t('techStatus')}</span>
                            <Choice id={`${form}-status`} value={status} onChange={setStatus}
                                options={(['new', 'reviewing', 'resolved'] as const).map(s => [s, t(`techStatus_${s}`)] as const)} />
                        </div>
                        <label htmlFor={`${form}-note`}>{t('techNote')}</label>
                        <Textarea id={`${form}-note`} value={note} maxLength={2000} onChange={event => setNote(event.target.value)} />
                        <label htmlFor={`${form}-issue`}>{t('techIssue')}</label>
                        <Input id={`${form}-issue`} type="url" maxLength={2048} value={issueUrl} onChange={event => setIssueUrl(event.target.value)} />
                        {detail.group.issueUrl && (
                            <Button type="button" className="self-start" variant="link" onClick={() => openExternal(detail.group.issueUrl!)}>
                                {t('techOpenIssue')}
                            </Button>
                        )}
                    </form>
                    <ItemGroup variant="card">
                        {detail.reports.map(report => (
                            <Item key={report.id}>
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
                                <ItemActions><Button variant="outline" size="sm" onClick={() => setReportId(report.id)}>{t('feedbackOpenCopy')}</Button></ItemActions>
                            </Item>
                        ))}
                    </ItemGroup>
                    {reportId && <ChatCopyDialog load={loadCopy} onClose={() => setReportId(null)} />}
                </>}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('close')}</Button>
                    {detail && <Button form={form} type="submit" disabled={busy}>{t('save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
