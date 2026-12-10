import { useEffect, useState } from 'react';
import { Alert, Badge, Button, ItemGroup, ItemSkeleton, SegmentedControl, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchTechReports, markTechRead, type TechFilter, type TechGroup } from '../../../publication/techReports';
import { fill, formatDate } from '../../../publication/format';
import { TECHNICAL_KINDS } from '../../../types';
import { userErrorMessage } from '../../../utils/userErrors';
import { Choice } from '../../form/Choice';
import { TechReportDetail } from './TechReportDetail';

const pageSize = 50;

export function TechReportsSection({ count, refreshCount }: { count: number; refreshCount: () => void }) {
    const { t, language } = useTheme();
    const [status, setStatus] = useState<TechFilter>('open');
    const [kind, setKind] = useState('');
    const [model, setModel] = useState('');
    const [days, setDays] = useState('30');
    const [offset, setOffset] = useState(0);
    const [groups, setGroups] = useState<TechGroup[] | null>(null);
    const [models, setModels] = useState<string[]>([]);
    const [more, setMore] = useState(false);
    const [error, setError] = useState('');
    const [revision, setRevision] = useState(0);
    const [selected, setSelected] = useState<string | null>(null);

    useEffect(() => {
        const abort = new AbortController();
        fetchTechReports({ status, kind, model, days, offset }, abort.signal).then(result => {
            setGroups(result.groups);
            setModels(result.models);
            setMore(result.more);
        }, err => {
            if (!abort.signal.aborted) setError(userErrorMessage(err, t, { fallbackKey: 'techLoadFailed' }));
        });
        return () => abort.abort();
    }, [status, kind, model, days, offset, revision, t]);

    // One read state for all system admins. The row shows it at once and
    // takes the server's answer back on failure.
    const setRead = (id: string, read: boolean) => {
        const readAt = read ? new Date().toISOString() : undefined;
        setGroups(prev => prev?.map(g => g.id === id ? { ...g, readAt } : g) ?? prev);
        markTechRead(id, read).catch(err => {
            setError(userErrorMessage(err, t, { fallbackKey: 'techSaveFailed' }));
        });
    };

    const reload = (page = 0) => {
        setOffset(page);
        setError('');
        setGroups(null);
        setRevision(value => value + 1);
    };

    return (
        <div className="flex flex-col gap-4">
            <p className="m-0 max-w-prose text-sm text-on-surface-variant">{t('techReportsIntro')}</p>
            <div className="flex flex-wrap items-center gap-3">
                <SegmentedControl aria-label={t('techStatus')} value={status}
                    onValueChange={(v) => { setStatus(v as TechFilter); reload(); }}
                    options={[
                        { value: 'open', label: fill(t('techOpenCount'), { n: count }) },
                        { value: 'resolved', label: t('techStatus_resolved') },
                        { value: 'all', label: t('techAll') },
                    ]} />
                <Choice label={t('techKind')} value={kind || 'all'} onChange={v => { setKind(v === 'all' ? '' : v); reload(); }}
                    options={[[ 'all', t('techAllKinds') ], ...TECHNICAL_KINDS.map(k => [k, t(`techKind_${k}`)] as const)]} />
                <Choice label={t('techModel')} value={model ? `model:${model}` : 'all'} onChange={v => { setModel(v === 'all' ? '' : v.slice(6)); reload(); }}
                    options={[[ 'all', t('techAllModels') ], ...models.map(m => [`model:${m}`, m] as const)]}
                />
                <Choice label={t('techPeriod')} value={days} onChange={v => { setDays(v); reload(); }}
                    options={['7', '30', '90', '365'].map(n => [n, fill(t('techPeriodDays'), { n })] as const)} />
            </div>
            {error ? <Alert tone="warning">{error}{' '}<Button variant="link" onClick={() => reload(offset)}>{t('asstRetry')}</Button></Alert>
                : !groups ? <ItemGroup variant="card" aria-busy="true"><ItemSkeleton lines={2} /><ItemSkeleton lines={2} /></ItemGroup>
                    : groups.length === 0 ? <p className="m-0 text-sm text-on-surface-variant">{t('techEmpty')}</p>
                        : <Table aria-label={t('techReportsTitle')}>
                            <TableHeader><TableRow>
                                {['techRead', 'techReport', 'techKind', 'techTopic', 'techModel', 'techReportedAt', 'techStatus'].map(key =>
                                    <TableHead key={key} scope="col">{t(key)}</TableHead>)}
                            </TableRow></TableHeader>
                            <TableBody>
                                {groups.map(group => <TableRow key={group.id}>
                                    <TableCell>
                                        <div className="flex flex-col items-start gap-1">
                                            <Badge tone={group.readAt ? 'neutral' : 'info'}>{t(group.readAt ? 'techReadState' : 'techUnreadState')}</Badge>
                                            <Button variant="link" size="sm" className="px-0" onClick={() => setRead(group.id, !group.readAt)}>
                                                {t(group.readAt ? 'techMarkUnread' : 'techMarkRead')}
                                            </Button>
                                        </div>
                                    </TableCell>
                                    <TableCell>
                                        <Button variant="link" size="sm" className={group.readAt ? 'px-0' : 'px-0 font-semibold'} onClick={() => { setSelected(group.id); if (!group.readAt) setRead(group.id, true); }}>
                                            {group.comment ? Array.from(group.comment).slice(0, 100).join('') + (Array.from(group.comment).length > 100 ? '…' : '') : t('fbNoComment')}
                                        </Button>
                                        {group.count > 1 && <div><Badge tone="neutral">{fill(t('techReportedTimes'), { n: group.count })}</Badge></div>}
                                    </TableCell>
                                    <TableCell>{t(`techKind_${group.kind}`)}</TableCell>
                                    <TableCell>{group.kbTitle || t('techPersonalChat')}</TableCell>
                                    <TableCell>{group.model || t('techUnknown')}</TableCell>
                                    <TableCell><time dateTime={group.reportedAt}>{formatDate(group.reportedAt, language)}</time></TableCell>
                                    <TableCell>{t(`techStatus_${group.status}`)}</TableCell>
                                </TableRow>)}
                            </TableBody>
                        </Table>}
            {groups && (offset > 0 || more) && <div className="flex gap-2">
                <Button variant="outline" disabled={offset === 0} onClick={() => reload(Math.max(0, offset - pageSize))}>{t('techPrevious')}</Button>
                <Button variant="outline" disabled={!more} onClick={() => reload(offset + pageSize)}>{t('techNext')}</Button>
            </div>}
            {selected && <TechReportDetail id={selected} onClose={() => setSelected(null)} onSaved={() => {
                setSelected(null);
                reload();
                refreshCount();
            }} />}
        </div>
    );
}
