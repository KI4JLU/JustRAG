import { Check, Star, X } from 'lucide-react';
import { cn } from '@ki4jlu/design-system';
import type { RatingSummary } from '../../publication/api';

/*
 * Small pieces the publication and feedback views share: the stars, the met /
 * not-met mark of a checkup rule, the rating bars. Texts and dates are in
 * publication/format.ts.
 */

type T = (key: string) => string;

/** Five stars, `value` of them filled (rounded). Decorative: say the number in text. */
export function Stars({ value, size = 14, className }: { value: number; size?: number; className?: string }) {
    const full = Math.round(value);
    return (
        <span aria-hidden="true" className={cn('inline-flex items-center gap-0.5', className)}>
            {[1, 2, 3, 4, 5].map((i) => (
                <Star
                    key={i}
                    style={{ width: size, height: size }}
                    className={i <= full ? 'fill-warning text-warning' : 'text-outline'}
                />
            ))}
        </span>
    );
}

/** The met / not-met mark of a rule. */
export function RuleMark({ met, t }: { met: boolean; t: T }) {
    return (
        <span
            role="img"
            aria-label={met ? t('pubRuleMet') : t('pubRuleNotMet')}
            className={cn(
                'inline-flex size-6 shrink-0 items-center justify-center rounded-full',
                met ? 'bg-success-container text-on-success-container' : 'bg-error-container text-on-error-container',
            )}
        >
            {met ? <Check className="size-3.5" strokeWidth={2.6} aria-hidden="true" /> : <X className="size-3.5" strokeWidth={2.6} aria-hidden="true" />}
        </span>
    );
}

/** The distribution bars of a rating (5 stars at the top). */
export function RatingBars({ rating }: { rating: RatingSummary }) {
    const max = Math.max(1, ...rating.distribution);
    return (
        <div className="flex min-w-0 flex-1 flex-col gap-1" aria-hidden="true">
            {[5, 4, 3, 2, 1].map((stars) => {
                const n = rating.distribution[stars - 1];
                return (
                    <div key={stars} className="grid grid-cols-[0.75rem_1fr_1.5rem] items-center gap-2 text-label-sm text-on-surface-variant">
                        <span>{stars}</span>
                        <span className="h-1.5 overflow-hidden rounded-full bg-surface-container-high">
                            <span className="block h-full rounded-full bg-warning" style={{ width: `${(n / max) * 100}%` }} />
                        </span>
                        <span className="text-right tabular-nums">{n}</span>
                    </div>
                );
            })}
        </div>
    );
}
