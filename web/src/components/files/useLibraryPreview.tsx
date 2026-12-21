import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { previewKindOf } from '../../utils/previewKind';
import { userErrorMessage } from '../../utils/userErrors';
import { withTruncationNote } from '../../utils/previewText';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { LibraryPreviewDialogs, type LibraryPreviewTarget } from './LibraryPreviewDialogs';
import type { PdfFocus } from '../../utils/passageMarks';
import type { PreviewBack } from '../preview/PreviewHeader';
import type { WebsiteSync } from '../sources/sourceDetails';

/** A topic's file without a library row (a synced source's entry). */
export interface KbFileRef { id: string; name: string; mime: string; kbId: string; origin?: string; page?: number; focus?: PdfFocus }

/** `onLeft`: called once when this preview is closed or makes way for another. */
export type OpenKbFile = (file: KbFileRef, returnFocus?: HTMLElement | null, back?: PreviewBack, onLeft?: () => void) => void;

/** The open page of a single-page website, kept up to date by whoever follows its source (useSourcePreview). */
export interface WebsitePreview {
    /** The sync state shown while file `fileId` is open. */
    setSync: (fileId: string, sync: WebsiteSync) => void;
    /** Shows `file`, the page's new copy, in place of `shownId`; false when it could not be read. */
    replace: (shownId: string, file: KbFileRef) => Promise<boolean>;
}

/** A topic copy whose tables are built (a spreadsheet's preview reads them). */
const INDEXED = new Set(['completed', 'partial']);

/**
 * The preview of the caller's own library file, as the sources list opens
 * one: the same dialogs, read through the owner-only library routes
 * (`/api/library/files/{id}/download`, `…/text`). A spreadsheet's preview
 * shows the tables a topic built from it, so it needs a topic copy that
 * finished embedding, in a topic the caller may preview. Returns the opener and the dialogs to render.
 */
export interface LibraryPreviewOptions {
    /** Download permission when opening a cited topic file. Library owners can download their own files. */
    canDownload?: boolean;
    /** Topics whose tables the caller may read (`previewSources`): a spreadsheet's preview picks among these. */
    canPreviewIn?: (kbId: string) => boolean;
    /** A topic to try first (the one open beside the side panel). */
    preferKb?: string;
}

export function useLibraryPreview({ canPreviewIn, preferKb, canDownload }: LibraryPreviewOptions = {}): {
    /** `back`: the way back to the list the file was opened from („‹ crawl"). */
    openPreview: (file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'kbs'>, returnFocus?: HTMLElement | null, back?: PreviewBack) => void;
    /** Opens a file of a topic that has no library row (a synced source's entry), read from that copy. */
    openKbFile: OpenKbFile;
    website: WebsitePreview;
    /** Drops the open preview and any load in flight, without moving focus (another preview opens). */
    cancel: () => void;
    previewHost: ReactNode;
} {
    const { t } = useTheme();
    const toast = useToast();
    const [open, setOpen] = useState<LibraryPreviewTarget | null>(null);
    // Every open and close starts a new request generation: a slow text
    // fetch that finishes later neither opens nor reports anything.
    const generation = useRef(0);
    // Focus goes back to the control that opened the preview.
    const opener = useRef<HTMLElement | null>(null);
    const onLeft = useRef<(() => void) | undefined>(undefined);
    const leave = useCallback(() => {
        const left = onLeft.current;
        onLeft.current = undefined;
        left?.();
    }, []);
    const close = useCallback(() => {
        leave();
        generation.current += 1;
        setOpen(null);
        const back = opener.current;
        opener.current = null;
        if (back?.isConnected) requestAnimationFrame(() => back.focus());
    }, [leave]);
    useEffect(() => () => { generation.current += 1; }, []);
    const cancel = useCallback(() => {
        leave();
        generation.current += 1;
        opener.current = null;
        setOpen(null);
    }, [leave]);

    // `returnFocus` names the control to focus on close when the focused one
    // goes away on open, such as a menu item.
    const openPreview = useCallback((file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'kbs' | 'origin'>, returnFocus?: HTMLElement | null, back?: PreviewBack) => {
        const show = (target: LibraryPreviewTarget) => setOpen(back ? { ...target, back } : target);
        leave();
        const { id, name, origin } = file;
        const download = `/api/library/files/${id}/download`;
        const run = ++generation.current;
        const current = () => run === generation.current;
        opener.current = returnFocus ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
        const kind = previewKindOf({ name, type: file.mime });
        // The text the server extracts: a document's, or a spreadsheet's sheets.
        const readText = () => {
            axios.get<{ text: string; markdown: boolean; truncated?: boolean }>(`${API_BASE_URL}/api/library/files/${id}/text`)
                .then(res => {
                    if (!current()) return;
                    const content = withTruncationNote(res.data.text, res.data.truncated === true, res.data.markdown, t('previewTextTruncated'));
                    show({ kind: 'text', id, name, content, format: res.data.markdown ? 'markdown' : 'text', extracted: true });
                })
                .catch(err => { if (current()) toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); });
        };
        switch (kind) {
            case 'pdf':
                show({ kind: 'pdf', id, name });
                return;
            case 'image':
            case 'audio':
            case 'video':
                show({ kind, id, name });
                return;
            case 'markdown':
            case 'text':
                axios.get<string>(`${API_BASE_URL}${download}`, { responseType: 'text' })
                    .then(res => { if (current()) show({ kind: 'text', id, name, content: String(res.data), format: kind, extracted: false, origin }); })
                    .catch(err => { if (current()) toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); });
                return;
            case 'document':
                readText();
                return;
            case 'spreadsheet': {
                // A topic copy whose tables are built, in a topic the caller may
                // preview; without one, the sheets as text (Atlas#142).
                const eligible = file.kbs.filter(k => INDEXED.has(k.status) && (canPreviewIn?.(k.kbId) ?? true));
                const copy = eligible.find(k => k.kbId === preferKb) ?? eligible[0];
                if (copy) show({ kind: 'sheet', name, kbId: copy.kbId, copyId: copy.fileId });
                else readText();
                return;
            }
            default:
                toast.info(t('previewNotSupported'));
        }
    }, [t, toast, canPreviewIn, preferKb, leave]);

    // The same kinds the topic's sources list previews, read through the
    // topic file routes.
    const openKbFile = useCallback<OpenKbFile>((file, returnFocus, back, left) => {
        leave();
        onLeft.current = left;
        const show = (target: LibraryPreviewTarget) => setOpen(back ? { ...target, back } : target);
        const { id, name, kbId, origin } = file;
        const kind = previewKindOf({ name, type: file.mime });
        const downloadPath = `/api/files/${id}/download`;
        const run = ++generation.current;
        const current = () => run === generation.current;
        const failed = (err: unknown) => { if (!current()) return; leave(); toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })); };
        opener.current = returnFocus ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
        switch (kind) {
            case 'pdf':
                show({ kind: 'pdf', id, name, downloadPath: `/api/files/${id}/preview`, page: file.page, focus: file.focus });
                return;
            case 'image':
            case 'audio':
            case 'video':
                show({ kind, id, name, kbFile: true });
                return;
            case 'spreadsheet':
                show({ kind: 'sheet', name, kbId, copyId: id });
                return;
            case 'markdown':
            case 'text':
                axios.get<string>(`${API_BASE_URL}/api/files/${id}/preview`, { responseType: 'text' })
                    .then(res => { if (current()) show({ kind: 'text', id, name, content: String(res.data), format: kind, extracted: false, downloadPath, origin }); })
                    .catch(failed);
                return;
            case 'document':
                axios.get<{ text: string; markdown: boolean; truncated?: boolean }>(`${API_BASE_URL}/api/files/${id}/text`)
                    .then(res => {
                        if (!current()) return;
                        const content = withTruncationNote(res.data.text, res.data.truncated === true, res.data.markdown, t('previewTextTruncated'));
                        show({ kind: 'text', id, name, content, format: res.data.markdown ? 'markdown' : 'text', extracted: true, downloadPath });
                    })
                    .catch(failed);
                return;
            default:
                opener.current = null;
                toast.info(t('previewNotSupported'));
        }
    }, [t, toast, leave]);

    const [websiteSync, setWebsiteSync] = useState<{ fileId: string; sync: WebsiteSync } | null>(null);
    const website = useMemo<WebsitePreview>(() => ({
        setSync: (fileId, sync) => setWebsiteSync({ fileId, sync }),
        replace: async (shownId, { id, name, origin }) => {
            try {
                const res = await axios.get<string>(`${API_BASE_URL}/api/files/${id}/preview`, { responseType: 'text' });
                setOpen(prev => (prev?.kind === 'text' && prev.id === shownId
                    ? { ...prev, id, name, origin, content: String(res.data), downloadPath: `/api/files/${id}/download` }
                    : prev));
                setWebsiteSync(prev => (prev?.fileId === shownId ? { ...prev, fileId: id } : prev));
                return true;
            } catch (err: unknown) {
                console.error('Failed to refresh the website preview:', err);
                return false;
            }
        },
    }), []);

    const previewHost = <LibraryPreviewDialogs canDownload={canDownload} open={open} onClose={close} onLeave={cancel} website={websiteSync} />;
    return { openPreview, openKbFile, website, cancel, previewHost };
}
