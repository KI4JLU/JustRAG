import { useState } from 'react';
import { Alert, Button, Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemSkeleton, ItemTitle, Progress, SegmentedControl } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { saveUpdateInterval } from '../../../publication/api';
import { updateDue, type TopicFreshnessState } from './topicFreshness';
import { fill, formatDate } from '../../../publication/format';
import { errorInfo, userErrorMessage } from '../../../utils/userErrors';

/** The intervals offered; a stored other one (set before, or through the API) is offered too. */
const INTERVAL_CHOICES = [1, 3, 6];
const NONE = 'none';

export function UpdateInterval({ kbId, freshness }: { kbId: string; freshness: TopicFreshnessState }) {
    const { t, language } = useTheme();
    const { data, error: loadError, reload, set } = freshness;
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState('');

    const save = async (months: number | null) => {
        setBusy(true);
        setError('');
        try {
            set(await saveUpdateInterval(kbId, months));
        } catch (err) {
            setError(userErrorMessage(err, t, { fallbackKey: 'updateIntervalSaveFailed' }));
            // The topic became shared meanwhile: read the interval again so „none" is gone.
            if (errorInfo(err).code === 'update_interval_required') reload();
        } finally {
            setBusy(false);
        }
    };
    if (loadError) {
        return <ItemGroup variant="card"><Alert tone="warning">{loadError}{' '}
            <Button variant="link" onClick={reload}>{t('asstRetry')}</Button>
        </Alert></ItemGroup>;
    }
    if (!data) return <ItemGroup variant="card"><ItemSkeleton lines={2} /></ItemGroup>;

    const value = data.updateIntervalMonths;
    const choices = value === null || INTERVAL_CHOICES.includes(value) ? INTERVAL_CHOICES : [...INTERVAL_CHOICES, value].sort((a, b) => a - b);
    const options = [
        ...(data.updateIntervalRequired ? [] : [{ value: NONE, label: t('updateIntervalNone') }]),
        ...choices.map(n => ({ value: String(n), label: intervalLabel(t, n, 'short') })),
    ];
    return (
        <ItemGroup variant="card">
            <Item className="flex-wrap">
                <ItemContent>
                    <ItemTitle>{t('updateIntervalLabel')}</ItemTitle>
                    <ItemDescription>
                        {value === null ? t('updateIntervalOff') : intervalLabel(t, value, 'long')}
                        {' · '}{t(data.updateIntervalRequired ? 'updateIntervalRequired' : 'updateIntervalOptional')}
                    </ItemDescription>
                </ItemContent>
                <ItemActions>
                    <SegmentedControl
                        aria-label={t('updateIntervalLabel')}
                        aria-busy={busy || undefined}
                        value={value === null ? NONE : String(value)}
                        onValueChange={v => { if (!busy) void save(v === NONE ? null : Number(v)); }}
                        options={options}
                    />
                </ItemActions>
                {value !== null && <UpdateProgress lastUpdatedAt={data.lastUpdatedAt} months={value} language={language} />}
                {error && <Alert tone="error" className="basis-full">{error}</Alert>}
            </Item>
        </ItemGroup>
    );
}

function intervalLabel(t: (key: string) => string, months: number, form: 'short' | 'long') {
    if (form === 'short') return fill(t(months === 1 ? 'updateIntervalChoiceOne' : 'updateIntervalChoice'), { n: months });
    return fill(t(months === 1 ? 'updateIntervalOne' : 'updateIntervalMonths'), { n: months });
}

/** How much of the interval since the last source update has passed, and when the next one is due. */
function UpdateProgress({ lastUpdatedAt, months, language }: { lastUpdatedAt?: string; months: number; language: string }) {
    const { t } = useTheme();
    // Read once per mount: the bar moves by days, not while the section is open.
    const [now] = useState(Date.now);
    if (!lastUpdatedAt) {
        return <p className="m-0 basis-full text-sm text-on-surface-variant">{t('updateIntervalNoSources')}</p>;
    }
    const start = new Date(lastUpdatedAt).getTime();
    const due = updateDue(lastUpdatedAt, months);
    const share = Math.min(100, Math.max(0, ((now - start) / (due.getTime() - start)) * 100));
    const overdue = now > due.getTime();
    const dueText = fill(t(overdue ? 'updateIntervalOverdue' : 'updateIntervalDue'), { date: formatDate(due.toISOString(), language) });
    return (
        <div className="flex basis-full flex-col gap-1.5" data-testid="update-progress">
            <Progress value={share} aria-label={t('updateIntervalProgress')} aria-valuetext={dueText} />
            <div className="flex flex-wrap justify-between gap-x-3 text-sm text-on-surface-variant">
                <span>{fill(t('updateIntervalLastUpdate'), { date: formatDate(lastUpdatedAt, language) })}</span>
                <span className={overdue ? 'font-medium text-error' : undefined}>{dueText}</span>
            </div>
        </div>
    );
}
