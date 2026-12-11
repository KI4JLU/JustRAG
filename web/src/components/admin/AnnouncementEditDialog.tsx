import { useId, useState } from 'react';
import {
    Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, FormControl, FormItem,
    FormLabel, Input, Label, SegmentedControl, Textarea,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { editAnnouncement, type AnnouncementContent, type PastAnnouncement } from '../../notifications/api';
import { userErrorMessage } from '../../utils/userErrors';
import { SYSTEM_NOTICE_TONES } from '../../utils/systemNotice';
import { EnglishNoticeFields } from './SystemNoticeEditorParts';
import { TONE_LABEL_KEYS } from './systemNoticeLabels';

/** The system notice's limits (siteconfig/system_notice.go). */
const TITLE_MAX = 80;
const TEXT_MAX = 1000;
const LABEL_MAX = 80;

const str = (v: unknown) => (typeof v === 'string' ? v : '');

/**
 * „Ankündigung bearbeiten": corrects a past announcement in place — in every
 * user's feed entry and in the history. No new notification goes out and the
 * read state stays (PATCH /api/admin/announcements/{id}). The server checks
 * the system notice's rules; its message shows as a toast.
 *
 * The dialog is portalled, but React events still bubble through the portal
 * to the system notice's form around the history: the submit stops here, or
 * it would also save (and publish) the notice being edited.
 */
export function AnnouncementEditDialog({ item, onClose, onSaved }: {
    item: PastAnnouncement;
    onClose: () => void;
    onSaved: () => void;
}) {
    const { t } = useTheme();
    const toast = useToast();
    const id = useId();
    const [content, setContent] = useState<Required<AnnouncementContent>>(() => ({
        title: str(item.data.title),
        text: str(item.data.text),
        titleEn: str(item.data.titleEn),
        textEn: str(item.data.textEn),
        tone: str(item.data.tone) || 'info',
        linkUrl: str(item.data.linkUrl),
        linkLabel: str(item.data.linkLabel),
    }));
    const [saving, setSaving] = useState(false);
    const set = (key: keyof AnnouncementContent) => (value: string) => setContent((c) => ({ ...c, [key]: value }));

    const save = (e: React.FormEvent) => {
        e.preventDefault();
        e.stopPropagation();
        if (saving || !content.text.trim()) return;
        setSaving(true);
        const patch: AnnouncementContent = { ...content };
        if (content.titleEn === str(item.data.titleEn)) delete patch.titleEn;
        if (content.textEn === str(item.data.textEn)) delete patch.textEn;
        editAnnouncement(item.id, patch).then(
            () => {
                toast.success(t('announcementEditSaved'));
                onSaved();
                onClose();
            },
            (err) => toast.error(userErrorMessage(err, t, { fallbackKey: 'announcementEditFailed' })),
        ).finally(() => setSaving(false));
    };

    return (
        // While a save runs the dialog stays: closing it then would let the
        // answer close a dialog opened for another announcement.
        <Dialog open onOpenChange={(open) => { if (!open && !saving) onClose(); }}>
            <DialogContent scrollable closeLabel={t('close')}>
                <form onSubmit={save} className="contents">
                    <DialogHeader>
                        <DialogTitle>{t('announcementEditTitle')}</DialogTitle>
                        <DialogDescription>{t('announcementEditIntro')}</DialogDescription>
                    </DialogHeader>
                    <FormItem>
                        {/* A group, not a control: its caption names it (`aria-labelledby`), no `for`. */}
                        <Label id={`${id}-tone`}>{t('systemNoticeTone')}</Label>
                        <SegmentedControl
                            aria-labelledby={`${id}-tone`}
                            value={content.tone}
                            onValueChange={set('tone')}
                            options={SYSTEM_NOTICE_TONES.map((tone) => ({ value: tone, label: t(TONE_LABEL_KEYS[tone]) }))}
                        />
                    </FormItem>
                    <FormItem>
                        <FormLabel>{t('systemNoticeTitle')}</FormLabel>
                        <FormControl>
                            <Input lang="de" value={content.title} maxLength={TITLE_MAX} onChange={(e) => set('title')(e.target.value)} />
                        </FormControl>
                    </FormItem>
                    <FormItem>
                        <FormLabel>{t('systemNoticeText')}</FormLabel>
                        <FormControl>
                            <Textarea lang="de" value={content.text} maxLength={TEXT_MAX} rows={4} required onChange={(e) => set('text')(e.target.value)} />
                        </FormControl>
                    </FormItem>
                    <EnglishNoticeFields title={content.titleEn} text={content.textEn} onTitle={set('titleEn')} onText={set('textEn')} />
                    <FormItem>
                        <FormLabel>{t('systemNoticeLinkUrl')}</FormLabel>
                        <FormControl>
                            <Input value={content.linkUrl} onChange={(e) => set('linkUrl')(e.target.value)} />
                        </FormControl>
                    </FormItem>
                    <FormItem>
                        <FormLabel>{t('systemNoticeLinkLabel')}</FormLabel>
                        <FormControl>
                            <Input value={content.linkLabel} maxLength={LABEL_MAX} disabled={!content.linkUrl.trim()} onChange={(e) => set('linkLabel')(e.target.value)} />
                        </FormControl>
                    </FormItem>
                    <DialogFooter>
                        <Button type="button" variant="outline" disabled={saving} onClick={onClose}>{t('cancel')}</Button>
                        <Button type="submit" disabled={saving || !content.text.trim()}>{t('save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
