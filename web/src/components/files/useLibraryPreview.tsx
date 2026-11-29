import { useCallback, useState, type ReactNode } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { previewKindOf } from '../../utils/previewKind';
import { userErrorMessage } from '../../utils/userErrors';
import type { LibraryFile } from '../../hooks/useLibraryFiles';
import { LibraryPreviewDialogs, type LibraryPreviewTarget } from './LibraryPreviewDialogs';

/** A topic copy whose tables are built (a spreadsheet's preview reads them). */
const INDEXED = new Set(['completed', 'partial']);

/**
 * The preview of the caller's own library file, as the sources list opens
 * one: the same dialogs, read through the owner-only library routes
 * (`/api/library/files/{id}/download`, `…/text`). A spreadsheet's preview
 * shows the tables a topic built from it, so it needs a topic copy that
 * finished embedding. Returns the opener and the dialogs to render.
 */
export function useLibraryPreview(): { openPreview: (file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'kbs'>) => void; previewHost: ReactNode } {
    const { t } = useTheme();
    const toast = useToast();
    const [open, setOpen] = useState<LibraryPreviewTarget | null>(null);
    const close = useCallback(() => setOpen(null), []);

    const openPreview = useCallback((file: Pick<LibraryFile, 'id' | 'name' | 'mime' | 'kbs'>) => {
        const { id, name } = file;
        const download = `/api/library/files/${id}/download`;
        const kind = previewKindOf({ name, type: file.mime });
        switch (kind) {
            case 'pdf':
                setOpen({ kind: 'pdf', id, name });
                return;
            case 'image':
            case 'audio':
            case 'video':
                setOpen({ kind, id, name });
                return;
            case 'markdown':
            case 'text':
                axios.get<string>(`${API_BASE_URL}${download}`, { responseType: 'text' })
                    .then(res => setOpen({ kind: 'text', id, name, content: String(res.data), format: kind, extracted: false }))
                    .catch(err => toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })));
                return;
            case 'document':
                axios.get<{ text: string; markdown: boolean }>(`${API_BASE_URL}/api/library/files/${id}/text`)
                    .then(res => setOpen({ kind: 'text', id, name, content: res.data.text, format: res.data.markdown ? 'markdown' : 'text', extracted: true }))
                    .catch(err => toast.error(userErrorMessage(err, t, { fallbackKey: 'previewLoadError' })));
                return;
            case 'spreadsheet': {
                const copy = file.kbs.find(k => INDEXED.has(k.status));
                if (copy) setOpen({ kind: 'sheet', name, kbId: copy.kbId, copyId: copy.fileId });
                else toast.info(t('filesSheetPreviewNeedsTopic'));
                return;
            }
            default:
                toast.info(t('previewNotSupported'));
        }
    }, [t, toast]);

    const previewHost = <LibraryPreviewDialogs open={open} onClose={close} />;
    return { openPreview, previewHost };
}
