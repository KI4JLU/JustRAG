import { useEffect, useState } from 'react';
import axios from 'axios';
import { Download } from 'lucide-react';
import { Alert, Button, Skeleton, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { MessageAttachment } from '../../types';
import { previewKindOf } from '../../utils/previewKind';
import { withTruncationNote } from '../../utils/previewText';
import { userErrorMessage } from '../../utils/userErrors';
import MessageContent from './MessageContent';
import { downloadAnswerFile, libraryFileUrl } from './downloadFile';
import { fileMeta } from './fileMeta';

/** Rendering more would stall the page; the download has all of it. */
const MAX_SHOWN = 300_000;

interface Shown { text: string; markdown: boolean }

async function readFile(file: MessageAttachment, signal: AbortSignal, cut: string): Promise<Shown> {
  const kind = previewKindOf({ name: file.name, type: file.mime });
  if (kind === 'markdown' || kind === 'text') {
    const { data } = await axios.get<string>(libraryFileUrl(file.userFileId, 'download'), { responseType: 'text', transformResponse: value => value, signal });
    const markdown = kind === 'markdown';
    return { markdown, text: withTruncationNote(data.slice(0, MAX_SHOWN), data.length > MAX_SHOWN, markdown, cut) };
  }
  // The text the server extracts: a Word file's, or a table's rows.
  const { data } = await axios.get<{ text: string; markdown: boolean; truncated?: boolean }>(libraryFileUrl(file.userFileId, 'text'), { signal });
  return { markdown: data.markdown, text: withTruncationNote(data.text.slice(0, MAX_SHOWN), !!data.truncated || data.text.length > MAX_SHOWN, data.markdown, cut) };
}

/** A file of an answer in the chat's side panel, to read beside the conversation. Keyed by file. */
export function AnswerFilePanel({ file }: { file: MessageAttachment }) {
  const { t, language } = useTheme();
  const toast = useToast();
  const [shown, setShown] = useState<Shown>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    readFile(file, controller.signal, t('previewTextTruncated')).then(setShown, err => { if (!controller.signal.aborted) setError(err); });
    return () => controller.abort();
  }, [file, t]);
  return (
    <section aria-label={file.name} className="flex min-h-0 flex-1 flex-col bg-surface">
      <div className="flex h-14 shrink-0 items-center gap-2 border-b border-outline-variant px-4">
        <div className="min-w-0 flex-1">
          <div className="truncate text-base font-semibold text-on-surface" title={file.name}>{file.name}</div>
          <div className="truncate text-xs text-on-surface-variant">{fileMeta(file, t, language)}</div>
        </div>
        <Button type="button" variant="ghost" size="icon" aria-label={t('agentDownload').replace('{name}', () => file.name)} title={t('sourcePanelDownload')}
          onClick={() => void downloadAnswerFile(file).catch(err => toast.error(userErrorMessage(err, t, { fallbackKey: 'downloadFailed' })))}>
          <Download className="size-4" aria-hidden="true" />
        </Button>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4" aria-busy={!shown && !error}>
        {error ? <Alert tone="error">{userErrorMessage(error, t, { fallbackKey: 'previewLoadError' })}</Alert>
          : !shown ? <Stack gap="md" aria-label={t('loading')}><Skeleton className="h-8 w-3/4" /><Skeleton className="h-24" /><Skeleton className="h-24" /><Skeleton className="h-24" /></Stack>
          : shown.markdown ? <MessageContent content={shown.text} blockRemoteMedia literalBrackets />
          : <pre className="m-0 whitespace-pre-wrap break-words font-mono text-[13px] text-on-surface">{shown.text}</pre>}
      </div>
    </section>
  );
}
