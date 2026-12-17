import { useEffect, useMemo, useRef, useState } from 'react';
import { Badge, Button, IconTile, Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle, ItemTrigger, PanelSection, Stack } from '@ki4jlu/design-system';
import { Download } from 'lucide-react';
import axios from 'axios';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useFilePanel } from '../../contexts/FilePanelContext';
import { sourceIconFor } from '../sidebar/sourceIconFor';
import { downloadAnswerFile, libraryFileUrl } from './downloadFile';
import { fileMeta } from './fileMeta';
import type { Message, MessageAttachment } from '../../types';
import { previewKindOf } from '../../utils/previewKind';
import { userErrorMessage } from '../../utils/userErrors';

async function loadPreview(id: string, mime: string, signal: AbortSignal) {
  const { data } = await axios.get<Blob>(libraryFileUrl(id, 'download'), { responseType: 'blob', signal });
  const bytes = new Uint8Array(await data.slice(0, 8).arrayBuffer());
  const signature = mime === 'image/png' ? [137, 80, 78, 71, 13, 10, 26, 10] : [255, 216, 255];
  if (signal.aborted || !signature.every((b, i) => bytes[i] === b)) return;
  const url = URL.createObjectURL(data.slice(0, data.size, mime));
  try {
    const image = new Image();
    image.src = url;
    await image.decode();
    signal.throwIfAborted();
    return url;
  } catch {
    URL.revokeObjectURL(url);
  }
}

interface Preview {
  controller: AbortController;
  url: Promise<string | undefined>;
  users: number;
}

const previews = new Map<string, Preview>();

function acquirePreview(id: string, mime: string) {
  let preview = previews.get(id);
  if (!preview) {
    const controller = new AbortController();
    preview = { controller, users: 0, url: loadPreview(id, mime, controller.signal).catch(() => undefined) };
    previews.set(id, preview);
  }
  const shared = preview;
  shared.users++;
  return { url: shared.url, release() {
    if (--shared.users) return;
    previews.delete(id);
    shared.controller.abort();
    void shared.url.then(url => { if (url) URL.revokeObjectURL(url); });
  } };
}

function OutputImage({ file }: { file: MessageAttachment }) {
  const ref = useRef<HTMLSpanElement>(null);
  const [url, setUrl] = useState<string>();
  useEffect(() => {
    const element = ref.current;
    if (!element || typeof IntersectionObserver === 'undefined') return;
    let active = true;
    let preview: ReturnType<typeof acquirePreview> | undefined;
    const observer = new IntersectionObserver(entries => {
      if (!active || preview || !entries.some(entry => entry.isIntersecting)) return;
      observer.disconnect();
      preview = acquirePreview(file.userFileId, file.mime);
      void preview.url.then(value => { if (active) setUrl(value); });
    }, { rootMargin: '200px' });
    observer.observe(element);
    return () => { active = false; observer.disconnect(); preview?.release(); };
  }, [file.userFileId, file.mime]);
  return <span ref={ref}>{url && <img src={url} alt={file.name} loading="lazy" className="max-w-full" />}</span>;
}

/**
 * The files an answer made, one card each: what it is, a click to read it
 * beside the chat, and the download as a button of its own.
 */
export function AgentFiles({ files, inline = false }: { files: MessageAttachment[]; inline?: boolean }) {
  const { t, language } = useTheme();
  const toast = useToast();
  const panel = useFilePanel();
  const download = (file: MessageAttachment) =>
    void downloadAnswerFile(file).catch(error => toast.error(userErrorMessage(error, t, { fallbackKey: 'downloadFailed' })));
  return <Stack asChild gap="sm"><ul className={`mx-0 mb-0 list-none p-0 ${inline ? 'mt-4 max-w-md' : 'mt-0'}`} aria-label={t('agentOutputFiles')}>
    {files.map(file => {
      const Icon = sourceIconFor({ name: file.name, type: file.mime, origin: '' });
      const readable = panel && previewKindOf({ name: file.name, type: file.mime });
      const isOpen = panel?.openFile?.userFileId === file.userFileId && panel.openFile.name === file.name;
      return <li key={JSON.stringify([file.userFileId, file.name])}>
        <Stack gap="sm">
          {inline && (file.mime === 'image/png' || file.mime === 'image/jpeg') && <OutputImage file={file} />}
          <Item variant="tinted" size="sm">
            <ItemMedia><IconTile tone="tint" size="md"><Icon aria-hidden="true" /></IconTile></ItemMedia>
            <ItemContent className="min-w-0">
              <ItemTitle className="min-w-0 max-w-full">
                {readable ? <ItemTrigger className="truncate" title={file.name} aria-current={isOpen || undefined} onClick={() => panel.open(file)}>{file.name}</ItemTrigger>
                  : <span className="truncate" title={file.name}>{file.name}</span>}
              </ItemTitle>
              <ItemDescription className="text-xs">{fileMeta(file, t, language)}</ItemDescription>
            </ItemContent>
            <ItemActions>
              <Button type="button" size="icon" variant="ghost" aria-label={t('agentDownload').replace('{name}', () => file.name)} title={t('sourcePanelDownload')}
                onClick={() => download(file)}><Download className="size-4" aria-hidden="true" /></Button>
            </ItemActions>
          </Item>
        </Stack>
      </li>;
    })}
  </ul></Stack>;
}

export function AgentFileSection({ messages }: { messages: Message[] }) {
  const { t } = useTheme();
  const files = useMemo(() => {
    const outputs = new Map<string, MessageAttachment>();
    for (const message of messages) {
      if (message.role === 'ai') for (const file of message.attachments ?? []) {
        outputs.set(JSON.stringify([file.userFileId, file.name]), file);
      }
    }
    return [...outputs.values()];
  }, [messages]);
  return files.length ? <PanelSection title={t('agentOutputFiles')} aside={<Badge>{files.length}</Badge>}>
    <AgentFiles files={files} />
  </PanelSection> : null;
}
