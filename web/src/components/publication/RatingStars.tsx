import { useState } from 'react';
import { Star } from 'lucide-react';
import { cn } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { fill } from '../../publication/format';

/** The 1–5 star choice of a topic rating, with the word for the stars shown. */
export function RatingStars({ value, onChange }: { value: number; onChange: (stars: number) => void }) {
    const { t } = useTheme();
    const [hover, setHover] = useState(0);
    const shown = hover || value;
    return (
        // eslint-disable-next-line jsx-a11y/interactive-supports-focus -- the stars inside are the focusable radios
        <div role="radiogroup" aria-label={t('rateStarsLabel')} className="flex items-center gap-1" onMouseLeave={() => setHover(0)}>
            {[1, 2, 3, 4, 5].map((n) => (
                // eslint-disable-next-line design-system/no-raw-ui-elements -- a star of a 1–5 rating (radio); the DS has no rating control yet
                <button
                    key={n}
                    type="button"
                    role="radio"
                    aria-checked={value === n}
                    aria-label={fill(t(n === 1 ? 'rateStarOne' : 'rateStarMany'), { n })}
                    className="rounded p-0.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus-ring"
                    onMouseEnter={() => setHover(n)}
                    onClick={() => onChange(n)}
                >
                    <Star aria-hidden="true" className={cn('size-7', n <= shown ? 'fill-warning text-warning' : 'text-outline')} />
                </button>
            ))}
            {shown > 0 && <span className="ml-2 text-sm font-semibold text-on-surface">{t(`rateWord${shown}`)}</span>}
        </div>
    );
}
