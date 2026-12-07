import { useEffect, useMemo, useState } from 'react';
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

function OutputImage({ file }: { file: MessageAttachment }) {
  const [url, setUrl] = useState<string>();
  useEffect(() => {
    const controller = new AbortController();
    let local: string | undefined;
    void axios.get<Blob>(downloadUrl(file.userFileId), { responseType: 'blob', signal: controller.signal }).then(async ({ data }) => {
      // A misleading filename or MIME label must never turn SVG/HTML bytes into a preview.
      const bytes = new Uint8Array(await data.slice(0, 8).arrayBuffer());
      const signature = file.mime === 'image/png' ? [137, 80, 78, 71, 13, 10, 26, 10] : [255, 216, 255];
      if (controller.signal.aborted || !signature.every((b, i) => bytes[i] === b)) return;
      local = URL.createObjectURL(data.slice(0, data.size, file.mime));
      setUrl(local);
    }).catch(() => { /* The download remains available. */ });
    return () => { controller.abort(); if (local) URL.revokeObjectURL(local); };
  }, [file.userFileId, file.mime]);
  return url ? <img src={url} alt={file.name} loading="lazy" className="max-w-full" /> : null;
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
