import { useEffect, useState } from 'react';
import { Loader2, Lock } from 'lucide-react';
import {
    Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Skeleton, Textarea,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useOptionalAppNav } from '../../contexts/AppNavContext';
import { fetchMyRating, saveRating, type MyRating } from '../../publication/api';
import { fill, formatDate } from '../../publication/format';
import { clearRatingRequest, useRatingRequest, type RatingRequest } from '../../publication/ratingRequest';
import { userErrorMessage } from '../../utils/userErrors';
import { RatingStars } from './RatingStars';

const MAX_COMMENT = 2000;

/**
 * Shows the rating dialog while a topic is requested (the `rating_requested`
 * notification's action), wherever the user is in the app.
 */
export function RatingRequestHost() {
    const req = useRatingRequest();
    if (!req) return null;
    return <TopicRatingDialog key={req.kbId} request={req} onClose={clearRatingRequest} />;
}

type Load = { state: 'loading' } | { state: 'failed' } | { state: 'ready'; mine: MyRating };

/**
 * Rates a topic in a dialog, independent of the chat's rating card: the same
 * stars and comment, prefilled with an existing rating. Only someone who used
 * the topic (an own chat in it) and, on a published public topic, joined it
 * can rate it — the server refuses everyone else — and the people who run it
 * are told their rating would not count.
 */
export function TopicRatingDialog({ request, onClose }: { request: RatingRequest; onClose: () => void }) {
    const { t, language } = useTheme();
    const toast = useToast();
    const nav = useOptionalAppNav();
    const [load, setLoad] = useState<Load>({ state: 'loading' });
    const [stars, setStars] = useState(0);
    const [comment, setComment] = useState('');
    const [busy, setBusy] = useState(false);

    useEffect(() => {
        let alive = true;
        fetchMyRating(request.kbId).then((mine) => {
            if (!alive) return;
            setLoad({ state: 'ready', mine });
            setStars(mine.stars ?? 0);
            setComment(mine.comment ?? '');
        }, () => { if (alive) setLoad({ state: 'failed' }); });
        return () => { alive = false; };
    }, [request.kbId]);

    const mine = load.state === 'ready' ? load.mine : null;
    const canRate = !!mine && mine.counts && !mine.joinRequired && mine.chatCount > 0;
    const openTopic = () => { onClose(); nav?.onOpenTopic(request.kbId); };

    const submit = async () => {
        if (!stars) return;
        setBusy(true);
        try {
            await saveRating(request.kbId, stars, comment);
            toast.success(t('rateThanks'));
            onClose();
        } catch (err) {
            toast.error(userErrorMessage(err, t, { fallbackKey: 'rateFailed' }));
            setBusy(false);
        }
    };

    let description: string;
    if (!mine) description = load.state === 'failed' ? t('rateLoadFailed') : t('rateDialogIntro');
    else if (!mine.counts) description = t('rateDialogManager');
    else if (mine.joinRequired) description = t('rateDialogJoin');
    else if (mine.chatCount === 0) description = t('rateDialogUnused');
    else if (mine.stars !== undefined) description = fill(t('rateDialogChange'), { date: formatDate(mine.updatedAt, language) });
    else description = t('rateDialogIntro');

    return (
        <Dialog open onOpenChange={(o) => { if (!o && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')}>
                <DialogHeader>
                    <DialogTitle>{fill(t('rateTitle'), { kb: request.kbName })}</DialogTitle>
                    <DialogDescription>{description}</DialogDescription>
                </DialogHeader>
                {load.state === 'loading' && (
                    <div className="flex flex-col gap-3" data-testid="rate-dialog-skeleton">
                        <Skeleton className="h-9 w-56" />
                        <Skeleton className="h-16 w-full" />
                    </div>
                )}
                {canRate && (
                    <div className="flex flex-col gap-3">
                        <RatingStars value={stars} onChange={setStars} />
                        <Textarea
                            aria-label={t('rateCommentLabel')}
                            placeholder={t('rateCommentPlaceholder')}
                            rows={3}
                            maxLength={MAX_COMMENT}
                            value={comment}
                            onChange={(e) => setComment(e.target.value)}
                        />
                        <span className="flex items-center gap-1.5 text-sm text-on-surface-variant">
                            <Lock className="size-3.5" aria-hidden="true" />{t('rateAnonymous')}
                        </span>
                    </div>
                )}
                <DialogFooter>
                    {canRate || load.state === 'loading' ? (
                        <>
                            <Button variant="outline" onClick={onClose} disabled={busy}>{t('rateLater')}</Button>
                            <Button onClick={() => void submit()} disabled={!canRate || !stars || busy}>
                                {busy && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}{t('rateSubmit')}
                            </Button>
                        </>
                    ) : (
                        <>
                            <Button variant="outline" onClick={onClose}>{t('close')}</Button>
                            {nav && <Button onClick={openTopic}>{t('notifActionOpenTopic')}</Button>}
                        </>
                    )}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
