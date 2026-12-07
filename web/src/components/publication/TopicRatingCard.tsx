import { useEffect, useState } from 'react';
import { Lock, Star, X } from 'lucide-react';
import { Button, Card, IconAction, Textarea, cn } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { fetchMyRating, saveRating, type MyRating } from '../../publication/api';
import { fill, formatDate } from '../../publication/format';

/** Chats in a topic before the card asks for a rating. */
const RATING_PROMPT_AFTER_CHATS = 3;
/** „Später" hides the card for this long. */
const LATER_MS = 7 * 24 * 60 * 60 * 1000;
const MAX_COMMENT = 2000;

const storageKey = (kbId: string) => `topic-rating-prompt:${kbId}`;

/** The viewer's own „Später" / „Nicht mehr fragen" (per browser; a convenience, not state). */
function dismissed(kbId: string): boolean {
    try {
        const raw = window.localStorage.getItem(storageKey(kbId));
        if (!raw) return false;
        if (raw === 'never') return true;
        return Date.now() - Number(raw) < LATER_MS;
    } catch {
        return false;
    }
}

function dismiss(kbId: string, value: 'never' | 'later') {
    try {
        window.localStorage.setItem(storageKey(kbId), value === 'never' ? 'never' : String(Date.now()));
    } catch {
        // Storage blocked: the card comes back next time, which is harmless.
    }
}

/**
 * Asks a member who has used the topic a few times how helpful it is: one
 * rating of 1–5 stars per person, with an optional comment, anonymous to the
 * topic's owners (PUT /api/kb/{id}/rating). The ratings decide whether the
 * topic may be proposed for publication. Not shown to the people who run the
 * topic (their rating does not count), nor to someone with a current rating or
 * who dismissed it. A rating too old to count (`current` false) is asked for
 * again, prefilled with the old stars and comment, so renewing is one click.
 */
export function TopicRatingCard({ kbId, kbName }: { kbId: string; kbName: string }) {
    const { t, language } = useTheme();
    const toast = useToast();
    const [mine, setMine] = useState<MyRating | null>(null);
    const [hidden, setHidden] = useState(() => dismissed(kbId));
    const [stars, setStars] = useState(0);
    const [hover, setHover] = useState(0);
    const [comment, setComment] = useState('');
    const [saving, setSaving] = useState(false);

    // Read once per topic: the server counts the user's chats in it.
    useEffect(() => {
        if (hidden) return;
        let alive = true;
        fetchMyRating(kbId).then((r) => {
            if (!alive) return;
            setMine(r);
            // An expired rating is the starting point of its renewal.
            if (r.stars !== undefined && !r.current) {
                setStars(r.stars);
                setComment(r.comment ?? '');
            }
        }, () => {});
        return () => { alive = false; };
    }, [kbId, hidden]);

    if (hidden || !mine || !mine.counts || mine.current || mine.chatCount < RATING_PROMPT_AFTER_CHATS) return null;
    const renewal = mine.stars !== undefined;

    const close = (how: 'never' | 'later') => { dismiss(kbId, how); setHidden(true); };
    const submit = async () => {
        if (!stars) return;
        setSaving(true);
        try {
            await saveRating(kbId, stars, comment);
            toast.success(t('rateThanks'));
            setHidden(true);
        } catch {
            toast.error(t('rateFailed'));
            setSaving(false);
        }
    };
    const shown = hover || stars;

    return (
        <Card role="region" aria-labelledby="topic-rate-title" className="mt-4 flex flex-col gap-3 p-4">
            <div className="flex items-start justify-between gap-3">
                <div className="flex flex-col gap-0.5">
                    <h2 id="topic-rate-title" className="m-0 text-base font-semibold text-on-surface">{fill(t(renewal ? 'rateRenewTitle' : 'rateTitle'), { kb: kbName })}</h2>
                    <p className="m-0 text-sm text-on-surface-variant">
                        {renewal ? fill(t('rateRenewIntro'), { date: formatDate(mine.updatedAt, language) }) : fill(t('rateIntro'), { n: mine.chatCount })}
                    </p>
                </div>
                <IconAction label={t('rateNever')} onClick={() => close('never')}><X aria-hidden="true" /></IconAction>
            </div>
            {/* eslint-disable-next-line jsx-a11y/interactive-supports-focus -- the stars inside are the focusable radios */}
            <div role="radiogroup" aria-label={t('rateStarsLabel')} className="flex items-center gap-1" onMouseLeave={() => setHover(0)}>
                {[1, 2, 3, 4, 5].map((n) => (
                    // eslint-disable-next-line design-system/no-raw-ui-elements -- a star of a 1–5 rating (radio); the DS has no rating control yet
                    <button
                        key={n}
                        type="button"
                        role="radio"
                        aria-checked={stars === n}
                        aria-label={fill(t(n === 1 ? 'rateStarOne' : 'rateStarMany'), { n })}
                        className="rounded p-0.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus-ring"
                        onMouseEnter={() => setHover(n)}
                        onClick={() => setStars(n)}
                    >
                        <Star aria-hidden="true" className={cn('size-7', n <= shown ? 'fill-warning text-warning' : 'text-outline')} />
                    </button>
                ))}
                {shown > 0 && <span className="ml-2 text-sm font-semibold text-on-surface">{t(`rateWord${shown}`)}</span>}
            </div>
            <Textarea
                aria-label={t('rateCommentLabel')}
                placeholder={t('rateCommentPlaceholder')}
                rows={2}
                maxLength={MAX_COMMENT}
                value={comment}
                onChange={(e) => setComment(e.target.value)}
            />
            <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <span className="flex items-center gap-1.5 text-sm text-on-surface-variant">
                    <Lock className="size-3.5" aria-hidden="true" />{t('rateAnonymous')}
                </span>
                <div className="flex gap-2">
                    <Button variant="outline" onClick={() => close('later')}>{t('rateLater')}</Button>
                    <Button onClick={() => void submit()} disabled={!stars || saving}>{t('rateSubmit')}</Button>
                </div>
            </div>
        </Card>
    );
}
