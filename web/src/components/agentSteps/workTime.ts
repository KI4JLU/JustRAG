import { createContext, useEffect, useState } from 'react';
import { useTheme } from '../../contexts/ThemeContext';

/**
 * When the agent began the answer that is being written (epoch ms), for the
 * one message it is still working on; null everywhere else. The agent chat
 * provides it, so the step header counts up while the agent works.
 */
export const AgentWorkContext = createContext<number | null>(null);

type T = (key: string) => string;

/** "29s" or "2m 19s", in the reader's language; under a second counts as one. */
export function formatWork(ms: number, t: T): string {
    const total = Math.max(1, Math.round(ms / 1000));
    const minutes = Math.floor(total / 60);
    const seconds = String(total % 60);
    return minutes === 0 ? t('workSeconds').replace('{s}', seconds)
        : t('workMinutes').replace('{m}', String(minutes)).replace('{s}', seconds);
}

/** "Working for 12s", counting up once a second from `start`; null without a start. */
export function useWorkingFor(start: number | null): string | null {
    const { t } = useTheme();
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        if (start === null) return;
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, [start]);
    return start === null ? null : t('agentWorking').replace('{d}', formatWork(Math.max(now, start) - start, t));
}
