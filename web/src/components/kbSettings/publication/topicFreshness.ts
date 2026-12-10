import { useCallback, useEffect, useState } from 'react';
import { useTheme } from '../../../contexts/ThemeContext';
import { fetchUpdateInterval, type TopicFreshness } from '../../../publication/api';
import { userErrorMessage } from '../../../utils/userErrors';

/** The topic's update interval and dates, read once for the whole section. */
export function useTopicFreshness(kbId: string) {
    const { t } = useTheme();
    const [data, setData] = useState<TopicFreshness | null>(null);
    const [error, setError] = useState('');
    const [retry, setRetry] = useState(0);
    useEffect(() => {
        const abort = new AbortController();
        fetchUpdateInterval(kbId, abort.signal).then(setData, err => {
            if (!abort.signal.aborted) setError(userErrorMessage(err, t, { fallbackKey: 'updateIntervalLoadFailed' }));
        });
        return () => abort.abort();
    }, [kbId, retry, t]);
    const reload = useCallback(() => { setError(''); setRetry(n => n + 1); }, []);
    return { data, error, reload, set: setData };
}

export type TopicFreshnessState = ReturnType<typeof useTopicFreshness>;

/** The next update is due one interval after the last source update, in calendar months (as the reminder counts). */
export function updateDue(lastUpdatedAt: string, months: number): Date {
    // As PostgreSQL's make_interval(months): a day past the target month's end
    // is that month's last day (31 Jan + 1 month = 28 Feb), not a spill into March.
    const due = new Date(lastUpdatedAt);
    const day = due.getDate();
    due.setDate(1);
    due.setMonth(due.getMonth() + months);
    due.setDate(Math.min(day, new Date(due.getFullYear(), due.getMonth() + 1, 0).getDate()));
    return due;
}
