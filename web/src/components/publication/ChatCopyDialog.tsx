import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { Alert, Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, ItemGroup, ItemSkeleton } from '@ki4jlu/design-system';
import { SourcePanelContext, type SourcePanelTarget } from '../../contexts/SourcePanelContext';
import { sourceMeta } from '../../utils/sourceDisplay';
import { SourceExcerpt } from '../sources/SourceExcerpt';
import { useTheme } from '../../contexts/ThemeContext';
import type { FeedbackSnapshot } from '../../publication/api';
import type { MessageSection } from '../../hooks/useMessageSections';

const MessageBubble = lazy(() => import('../chat/MessageBubble'));

interface Props {
    load: (signal: AbortSignal) => Promise<FeedbackSnapshot>;
    onClose: () => void;
}

export function ChatCopyDialog({ load, onClose }: Props) {
    const { t } = useTheme();
    const [snapshot, setSnapshot] = useState<FeedbackSnapshot | null>(null);
    const [failed, setFailed] = useState(false);
    const [retry, setRetry] = useState(0);
    const [target, setTarget] = useState<SourcePanelTarget | null>(null);
    const sourcePanel = useMemo(() => ({ target, open: setTarget, close: () => setTarget(null) }), [target]);
    const passage = target?.source.passages[target.passage];
    useEffect(() => {
        const abort = new AbortController();
        load(abort.signal).then(setSnapshot, () => { if (!abort.signal.aborted) setFailed(true); });
        return () => abort.abort();
    }, [load, retry]);

    const skeleton = <ItemGroup aria-busy="true"><ItemSkeleton lines={2} /><ItemSkeleton lines={3} /></ItemGroup>;
    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent closeLabel={t('close')} size="xl" scrollable="body">
                <DialogHeader>
                    <DialogTitle>{t('feedbackCopyTitle')}</DialogTitle>
                    <DialogDescription>{t('feedbackCopyDescription')}</DialogDescription>
                </DialogHeader>
                <div className="flex min-h-0 flex-col">
                    <DialogBody>
                        {failed
                            ? <Alert tone="warning">{t('feedbackCopyFailed')}</Alert>
                            : snapshot
                                ? <SourcePanelContext.Provider value={sourcePanel}>
                                    <Suspense fallback={skeleton}><div className="flex flex-col gap-5">
                                        {snapshot.messages.map((message, index) => (
                                            <CopiedMessage key={index} id={`copy-${index}`} message={message} />
                                        ))}
                                    </div></Suspense>
                                </SourcePanelContext.Provider>
                                : skeleton}
                        {target && passage && (
                            <Dialog open onOpenChange={open => { if (!open) setTarget(null); }}>
                                <DialogContent size="lg" scrollable closeLabel={t('close')}>
                                    <DialogHeader>
                                        <DialogTitle>{target.source.fileName}</DialogTitle>
                                        <DialogDescription>{sourceMeta(t, target.source, passage)}</DialogDescription>
                                    </DialogHeader>
                                    <SourceExcerpt content={passage.content} focus={target.focus} />
                                    <DialogFooter><Button onClick={() => setTarget(null)}>{t('close')}</Button></DialogFooter>
                                </DialogContent>
                            </Dialog>
                        )}
                    </DialogBody>
                    <DialogFooter>
                        {failed && <Button variant="outline" onClick={() => { setFailed(false); setRetry(retry + 1); }}>{t('asstRetry')}</Button>}
                        <Button onClick={onClose}>{t('close')}</Button>
                    </DialogFooter>
                </div>
            </DialogContent>
        </Dialog>
    );
}

function CopiedMessage({ id, message }: { id: string; message: FeedbackSnapshot['messages'][number] }) {
    const [open, setOpen] = useState(false);
    const toggle = (_key: string, section: MessageSection) => { if (section === 'sources') setOpen(value => !value); };
    return <MessageBubble readOnly message={{ ...message, id, sources: message.sources ?? undefined }} sourcesOpen={open} onToggleSection={toggle} />;
}
