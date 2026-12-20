import React, { memo, useEffect, useId, useRef, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { Button, DialogFooter, TokenInput, TokenInputChip } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { parseWebsiteLinks, type EnteredLink, type WebsiteFailure } from '../../utils/websiteLinks';
import { webSourceTitle } from '../sources/sourceDetails';
import { SourceModal } from './SourceModal';

interface WebsiteModalProps {
    show: boolean;
    onClose: () => void;
    /** Adds each address as a source; resolves with the ones that failed. */
    onAdd: (urls: string[]) => Promise<WebsiteFailure[]>;
}

/** A link in the field; `error` says why it is no address or was not added. */
type LinkChip = EnteredLink & { error?: string };

/**
 * Adds websites as sources: every link entered becomes a chip, red at once
 * when it is no web address, and each is its own source. The dialog closes
 * when all were added; links that failed stay as red chips with their reason,
 * and adding again retries them.
 */
const WebsiteModalContent: React.FC<Omit<WebsiteModalProps, 'show'>> = ({ onClose, onAdd }) => {
    const { t } = useTheme();
    const toast = useToast();
    const id = useId();
    const [text, setText] = useState('');
    const [links, setLinks] = useState<LinkChip[]>([]);
    const [adding, setAdding] = useState(false);
    const open = useRef(true);
    useEffect(() => {
        open.current = true;
        return () => { open.current = false; };
    }, []);

    /** `links` with those in `input` added; a page already in the field is not added twice. */
    const withLinks = (input: string): LinkChip[] => {
        const have = new Set(links.map(l => l.key));
        return [...links, ...parseWebsiteLinks(input).filter(l => !have.has(l.key)).map(l => (
            l.url ? l : { ...l, error: t('websiteLinkInvalid').replace('{name}', () => l.entry) }
        ))];
    };
    const enter = (input: string) => {
        setLinks(withLinks(input));
        setText('');
    };

    const submit = async () => {
        if (adding) return;
        // Text not yet ended with a comma counts too.
        const all = withLinks(text);
        const urls = all.flatMap(l => l.url ?? []);
        setText('');
        if (urls.length === 0) {
            setLinks(all);
            return;
        }
        setLinks(all.map(l => (l.url ? { ...l, error: undefined } : l)));
        setAdding(true);
        const failed = new Map((await onAdd(urls)).map(f => [f.url, f.message]));
        // Closed while the pages were loading: the result still has to be seen.
        if (!open.current) {
            for (const message of new Set(failed.values())) toast.error(message);
            return;
        }
        setAdding(false);
        const left = all.filter(l => !l.url || failed.has(l.url));
        if (left.length === 0) {
            onClose();
            return;
        }
        setLinks(left.map(l => ({ ...l, error: (l.url && failed.get(l.url)) ?? l.error })));
    };

    const errors = [...new Set(links.flatMap(l => l.error ?? []))];

    return (
        <SourceModal
            title={t('website')}
            show
            scrollable
            onClose={onClose}
            footer={(
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('cancel')}</Button>
                    <Button type="submit" form={`${id}-form`} disabled={adding || (!text.trim() && !links.some(l => l.url))}>
                        {adding ? t('websiteAdding') : t('websiteAdd')}
                    </Button>
                </DialogFooter>
            )}
        >
            <div className="text-sm text-on-surface-variant">{t('websiteDesc')}</div>
            <form
                id={`${id}-form`}
                className="flex flex-col gap-2"
                onSubmit={(e) => { e.preventDefault(); void submit(); }}
            >
                <span id={`${id}-label`} className="text-sm font-medium">{t('websiteLinks')}</span>
                <TokenInput
                    aria-labelledby={`${id}-label`}
                    aria-describedby={errors.length > 0 ? `${id}-hint ${id}-errors` : `${id}-hint`}
                    aria-invalid={errors.length > 0 ? true : undefined}
                    chipsLabel={t('websiteLinksEntered')}
                    placeholder={links.length === 0 ? t('websiteLinksPlaceholder') : undefined}
                    autoComplete="off"
                    inputMode="url"
                    readOnly={adding}
                    value={text}
                    onValueChange={setText}
                    onCommit={(entries) => enter(entries.join(' '))}
                    onRemoveLast={() => { if (!adding) setLinks(prev => prev.slice(0, -1)); }}
                    onKeyDown={(e) => {
                        // No address has a space: it ends one, like the comma.
                        if (e.key === ' ') {
                            e.preventDefault();
                            if (text.trim()) enter(text);
                        }
                    }}
                    // A pasted link is a whole one: it becomes a chip at once. Split here,
                    // not by the field, which would cut an address at its own comma.
                    onPaste={(e) => {
                        e.preventDefault();
                        if (adding) return;
                        const { selectionStart, selectionEnd } = e.currentTarget;
                        enter(text.slice(0, selectionStart ?? text.length) + e.clipboardData.getData('text/plain') + text.slice(selectionEnd ?? text.length));
                    }}
                    // eslint-disable-next-line jsx-a11y/no-autofocus -- focus first field on dialog open (WAI-ARIA dialog pattern)
                    autoFocus
                >
                    {links.map(link => (
                        <TokenInputChip
                            key={link.key}
                            label={link.url ? webSourceTitle(link.url) : link.entry}
                            title={link.url ?? link.entry}
                            tone={link.error ? 'error' : 'default'}
                            leading={adding && link.url ? <Loader2 className="ml-1.5 size-4 animate-spin" aria-hidden="true" /> : undefined}
                            labels={{
                                remove: (name) => t('websiteLinkRemove').replace('{name}', () => name),
                                error: t('websiteLinkNotAdded'),
                            }}
                            onRemove={adding ? undefined : () => setLinks(prev => prev.filter(l => l.key !== link.key))}
                        />
                    ))}
                </TokenInput>
                <div id={`${id}-hint`} className="text-xs text-on-surface-variant">{t('websiteLinksHint')}</div>
                {errors.length > 0 && (
                    <div id={`${id}-errors`} role="alert" className="flex flex-col gap-2 text-sm break-words text-error">
                        {errors.map(message => <div key={message}>{message}</div>)}
                    </div>
                )}
            </form>
        </SourceModal>
    );
};

const WebsiteModalComp: React.FC<WebsiteModalProps> = ({ show, ...rest }) =>
    show ? <WebsiteModalContent {...rest} /> : null;

export const WebsiteModal = memo(WebsiteModalComp);
