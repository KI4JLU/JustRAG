import { useEffect, useMemo, useRef, useState } from 'react';
import { Badge, Button, PanelSection, Stack } from '@ki4jlu/design-system';
import { Download } from 'lucide-react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { Message, MessageAttachment } from '../../types';
import { triggerDownload } from '../../utils/exportAnswer';
import { userErrorMessage } from '../../utils/userErrors';

function downloadUrl(id: string) {
  return `${API_BASE_URL}/api/library/files/${encodeURIComponent(id)}/download`;
}

async function loadPreview(id: string, mime: string, signal: AbortSignal) {
  const { data } = await axios.get<Blob>(downloadUrl(id), { responseType: 'blob', signal });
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

export function AgentFiles({ files, inline = false }: { files: MessageAttachment[]; inline?: boolean }) {
  const { t } = useTheme();
  const toast = useToast();
  const download = async (file: MessageAttachment) => {
    try {
      const { data } = await axios.get<Blob>(downloadUrl(file.userFileId), { responseType: 'blob' });
      triggerDownload(data, file.name);
    } catch (error) {
      toast.error(userErrorMessage(error, t, { fallbackKey: 'downloadFailed' }));
    }
  };
  return <Stack asChild direction="row" gap="sm" wrap><ul aria-label={t('agentOutputFiles')}>
    {files.map(file => <li key={JSON.stringify([file.userFileId, file.name])}>
      <Stack align="start" gap="sm">
        {inline && (file.mime === 'image/png' || file.mime === 'image/jpeg') && <OutputImage file={file} />}
        <Button size="sm" variant="outline" aria-label={t('agentDownload').replace('{name}', file.name)}
          onClick={() => void download(file)}><Download aria-hidden="true" /><span className="truncate">{file.name}</span></Button>
      </Stack>
    </li>)}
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
