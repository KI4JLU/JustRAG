import { describe, expect, it } from 'vitest';
import { translations } from '../../i18n/translations';
import { formatWork } from './workTime';

const de = (k: string) => translations[k as keyof typeof translations]?.de ?? k;
const en = (k: string) => translations[k as keyof typeof translations]?.en ?? k;

describe('formatWork', () => {
    // Oracle: seconds rounded, split at 60; anything under a second is one second.
    it.each([[29_000, '29s', '29 Sek.'], [139_000, '2m 19s', '2 Min. 19 Sek.'], [200, '1s', '1 Sek.'], [60_000, '1m 0s', '1 Min. 0 Sek.']])(
        '%d ms', (ms, english, german) => {
            expect(formatWork(ms, en)).toBe(english);
            expect(formatWork(ms, de)).toBe(german);
        });
});
