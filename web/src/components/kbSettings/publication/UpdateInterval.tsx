import { useEffect, useId, useState } from 'react';
import { Alert, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemSkeleton, ItemTitle } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchUpdateInterval, saveUpdateInterval } from '../../../publication/api';
import { fill } from '../../../publication/format';
import { userErrorMessage } from '../../../utils/userErrors';

export function UpdateInterval({ kbId }: { kbId: string }) {
    const { t } = useTheme();
    const [value, setValue] = useState<number | null>(null);
    const [loadError, setLoadError] = useState('');
    const [retry, setRetry] = useState(0);
    const [editing, setEditing] = useState(false);
    const [draft, setDraft] = useState('');
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');
    const id = useId();
    useEffect(() => {
        const abort = new AbortController();
        fetchUpdateInterval(kbId, abort.signal).then(setValue, err => {
            if (!abort.signal.aborted) setLoadError(userErrorMessage(err, t, { fallbackKey: 'updateIntervalLoadFailed' }));
        });
        return () => abort.abort();
    }, [kbId, retry, t]);

    const months = Number(draft);
    const valid = Number.isInteger(months) && months >= 1 && months <= 36;
    const save = async () => {
        if (!valid) return;
        setBusy(true);
        setError('');
        try {
            await saveUpdateInterval(kbId, months);
            setValue(months);
            setEditing(false);
        } catch (err) {
            setError(userErrorMessage(err, t, { fallbackKey: 'updateIntervalSaveFailed' }));
        } finally {
            setBusy(false);
        }
    };
    return (
        <ItemGroup variant="card">
            {loadError ? <Alert tone="warning">{loadError}{' '}
                <Button variant="link" onClick={() => { setLoadError(''); setRetry(retry + 1); }}>{t('asstRetry')}</Button>
            </Alert> : value === null ? <ItemSkeleton lines={2} /> : (
                <Item>
                    <ItemContent>
                        <ItemTitle>{t('updateIntervalLabel')}</ItemTitle>
                        <ItemDescription>{fill(t(value === 1 ? 'updateIntervalOne' : 'updateIntervalMonths'), { n: value })}</ItemDescription>
                    </ItemContent>
                    <ItemActions><Button variant="outline" size="sm" onClick={() => {
                        setDraft(String(value)); setError(''); setEditing(true);
                    }}>{t('edit')}</Button></ItemActions>
                </Item>
            )}
            {editing && (
                <Dialog open onOpenChange={open => { if (!open && !busy) setEditing(false); }}>
                    <DialogContent closeLabel={t('close')}>
                        <DialogHeader>
                            <DialogTitle>{t('updateIntervalLabel')}</DialogTitle>
                            <DialogDescription>{t('updateIntervalHint')}</DialogDescription>
                        </DialogHeader>
                        <form id={id} onSubmit={event => { event.preventDefault(); void save(); }} className="flex flex-col gap-2">
                            <label htmlFor={`${id}-months`}>{t('updateIntervalUnit')}</label>
                            <Input id={`${id}-months`} type="number" required min={1} max={36} value={draft} onChange={event => setDraft(event.target.value)} />
                            {error && <Alert tone="error">{error}</Alert>}
                        </form>
                        <DialogFooter>
                            <Button variant="outline" disabled={busy} onClick={() => setEditing(false)}>{t('cancel')}</Button>
                            <Button form={id} type="submit" disabled={!valid || busy || months === value}>{t('save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </ItemGroup>
    );
}
