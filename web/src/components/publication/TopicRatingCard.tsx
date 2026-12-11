import { useEffect, useState } from 'react';
import { Lock, X } from 'lucide-react';
import { Button, Card, IconAction, Textarea } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { STORAGE_NAMESPACE } from '../../hooks/useStoredFlag';
import { useToast } from '../../contexts/ToastContext';
import { fetchMyRating, saveRating, type MyRating } from '../../publication/api';
import { fill, formatDate } from '../../publication/format';
import { RatingStars } from './RatingStars';
import { markRated, useRatedInSession } from '../../publication/ratingRequest';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

/** Chats in a topic before the card asks for a rating. */
const RATING_PROMPT_AFTER_CHATS = 3;
/** „Später" hides the card for this long. */
const LATER_MS = 7 * 24 * 60 * 60 * 1000;
const MAX_COMMENT = 2000;

/** Per user and topic, so a second account on the same browser is asked on its own. */
const storageKey = (userId: string, kbId: string) => `${STORAGE_NAMESPACE}topicRating.prompt.${userId}.${kbId}`;

/** The viewer's own „Später" / „Nicht mehr fragen" (per browser; a convenience, not state). */
function dismissed(key: string): boolean {
    try {
        const raw = window.localStorage.getItem(key);
        if (!raw) return false;
        if (raw === 'never') return true;
        return Date.now() - Number(raw) < LATER_MS;
    } catch {
        return false;
    }
}

function dismiss(key: string, value: 'never' | 'later') {
    try {
        window.localStorage.setItem(key, value === 'never' ? 'never' : String(Date.now()));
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
    const { user } = useAuth();
    const promptKey = storageKey(user.id, kbId);
    const [hidden, setHidden] = useState(() => dismissed(promptKey));
    const [stars, setStars] = useState(0);
    const [comment, setComment] = useState('');
    const [saving, setSaving] = useState(false);
    // Rated meanwhile in the reminder's dialog: nothing left to ask.
    const ratedElsewhere = useRatedInSession(kbId);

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

    if (hidden || ratedElsewhere || !mine || !mine.counts || mine.joinRequired || mine.notPublishedReadOnly || mine.current || mine.chatCount < RATING_PROMPT_AFTER_CHATS) return null;
    const renewal = mine.stars !== undefined;

    const close = (how: 'never' | 'later') => { dismiss(promptKey, how); setHidden(true); };
    const submit = async () => {
        if (!stars) return;
        setSaving(true);
        try {
            await saveRating(kbId, stars, comment);
            markRated(kbId);
            toast.success(t('rateThanks'));
            setHidden(true);
        } catch (err) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'rateFailed' }));
            setSaving(false);
            // Staged since the card loaded: rating waits for publication.
            if (errorInfo(err).code === 'kb_not_published_readonly') setHidden(true);
        }
    };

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
            <RatingStars value={stars} onChange={setStars} />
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
