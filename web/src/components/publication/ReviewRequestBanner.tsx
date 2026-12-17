import { useState } from 'react';
import { ClipboardCheck, Info, Loader2 } from 'lucide-react';
import {
    Alert, AlertAction, AlertDescription, AlertTitle, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader,
    DialogTitle, SelectableCard, SelectableCardGroup, Textarea,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { submitReview, type MyReview, type Recommendation } from '../../publication/api';
import { fill, formatDate } from '../../publication/format';
import { errorInfo, userErrorMessage } from '../../utils/userErrors';

const RECOMMENDATIONS: Recommendation[] = ['recommend', 'recommend_with_changes', 'not_recommend'];
const MAX_COMMENT = 2000;

/**
 * Above a topic's chat, for a person the system admins asked for an expert
 * review of it: what is asked, until when they can read the topic, and the
 * way to the recommendation form. Nothing for everyone else (the request is
 * 404 then). After the recommendation the read access ends, so the app takes
 * the user back to their topics.
 */
export function ReviewRequestBanner({ kbId, kbName, review, onDone }: { kbId: string; kbName: string; review: MyReview; onDone: () => void }) {
    const { t, language } = useTheme();
    const [open, setOpen] = useState(false);

    return (
        <>
            <Alert tone="info" icon={<ClipboardCheck aria-hidden="true" />} className="w-full max-w-3xl text-left">
                <AlertTitle>{t('revBannerTitle')}</AlertTitle>
                <AlertDescription>
                    <span className="flex flex-col gap-1">
                        <span>{fill(t('revBannerText'), { date: formatDate(review.dueAt, language) })}</span>
                        {review.note && (
                            <span className="text-on-surface-variant">
                                {review.requestedBy ? `„${review.note}“ – ${review.requestedBy.name}` : `„${review.note}“`}
                            </span>
                        )}
                    </span>
                </AlertDescription>
                <AlertAction>
                    <Button size="sm" onClick={() => setOpen(true)}>{t('revGive')}</Button>
                </AlertAction>
            </Alert>
            {open && (
                <ReviewDialog
                    kbId={kbId}
                    kbName={kbName}
                    dueAt={review.dueAt}
                    onClose={() => setOpen(false)}
                    onDone={() => { setOpen(false); onDone(); }}
                />
            )}
        </>
    );
}

function ReviewDialog({ kbId, kbName, dueAt, onClose, onDone }: { kbId: string; kbName: string; dueAt: string; onClose: () => void; onDone: () => void }) {
    const { t, language } = useTheme();
    const toast = useToast();
    const [rec, setRec] = useState<Recommendation>('recommend');
    const [comment, setComment] = useState('');
    const [busy, setBusy] = useState(false);
    const needsReason = rec === 'not_recommend' && !comment.trim();

    const submit = async () => {
        setBusy(true);
        try {
            await submitReview(kbId, rec, comment.trim());
            toast.success(fill(t('revThanks'), { kb: kbName }));
            onDone();
        } catch (err) {
            if (errorInfo(err).code === 'publication_review_closed') {
                // The review ended meanwhile (deadline, decision): the banner goes.
                toast.error(userErrorMessage(err, t));
                onDone();
                return;
            }
            // A mapped code names the cause; anything else keeps the form's own message.
            toast.error(errorInfo(err).code ? userErrorMessage(err, t, { fallbackKey: 'revFailed' }) : t('revFailed'));
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(o) => { if (!o && !busy) onClose(); }}>
            <DialogContent closeLabel={t('close')}>
                <DialogHeader>
                    <DialogTitle>{t('revTitle')}</DialogTitle>
                    <DialogDescription>{fill(t('revSubtitle'), { kb: kbName, date: formatDate(dueAt, language) })}</DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-4">
                    <SelectableCardGroup
                        aria-label={t('revYour')}
                        className="flex flex-col gap-2"
                        value={rec}
                        onValueChange={(v: string) => { if (v) setRec(v as Recommendation); }}
                    >
                        {RECOMMENDATIONS.map((r) => (
                            <SelectableCard key={r} value={r} className="flex flex-col items-start gap-0.5 p-3 text-left">
                                <span className="text-sm font-semibold text-on-surface">{t(`revOpt_${r}`)}</span>
                                <span className="text-sm text-on-surface-variant">{t(`revOpt_${r}_hint`)}</span>
                            </SelectableCard>
                        ))}
                    </SelectableCardGroup>
                    <div className="flex flex-col gap-1.5">
                        <label htmlFor="rev-comment" className="text-sm font-semibold text-on-surface">
                            {t('revReason')} <span className="font-normal text-on-surface-variant">{t('revReasonHint')}</span>
                        </label>
                        <Textarea id="rev-comment" rows={3} maxLength={MAX_COMMENT} value={comment} onChange={(e) => setComment(e.target.value)} />
                    </div>
                    <p className="m-0 flex items-start gap-2 text-sm text-on-surface-variant">
                        <Info className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{t('revPrivacy')}
                    </p>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={busy}>{t('cancel')}</Button>
                    <Button onClick={() => void submit()} disabled={busy || needsReason}>
                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}{t('revSend')}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
