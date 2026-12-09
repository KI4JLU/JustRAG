import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { ReactNode, RefObject } from 'react';
import { Paperclip } from 'lucide-react';
import {
  PromptInput, PromptInputAttachment, PromptInputAttachments, PromptInputButton, InputGroupAddon,
  usePromptInputAttachments,
} from '@ki4jlu/design-system';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { useChat } from '../../hooks/useChat';
import { useUploadStorageNotice } from '../../hooks/useUploadStorageNotice';
import { ChatAttachmentUploadError, toMessageAttachments, uploadChatAttachment, type UploadedChatAttachment } from '../../utils/chatAttachments';

interface Props {
  chat: ReturnType<typeof useChat>;
  locked: boolean;
  children: ReactNode;
}

type Files = ReturnType<typeof usePromptInputAttachments>;

function AttachButton({ locked, attachmentsRef, confirm }: {
  locked: boolean; attachmentsRef: RefObject<Files | null>; confirm: () => Promise<boolean>;
}) {
  const { t } = useTheme();
  const attachments = usePromptInputAttachments();
  const { files, remove } = attachments;
  const seen = useRef(new Set<string>());
  useLayoutEffect(() => {
    attachmentsRef.current = attachments;
    return () => { attachmentsRef.current = null; };
  }, [attachments, attachmentsRef]);
  useEffect(() => {
    const added = files.filter(file => !seen.current.has(file.id));
    seen.current = new Set(files.map(file => file.id));
    if (added.length) void confirm().then(ok => { if (!ok) added.forEach(file => remove(file.id)); });
  }, [files, remove, confirm]);
  return <PromptInputButton type="button" disabled={locked} aria-label={t('agentAttachFiles')} title={t('agentAttachFiles')}
    onClick={attachments.openFileDialog}><Paperclip aria-hidden="true" /></PromptInputButton>;
}

export function AgentComposerForm({ chat, locked, children }: Props) {
  const { t, language } = useTheme();
  const { user } = useAuth();
  const notice = useUploadStorageNotice(user.id, 'agent');
  const toast = useToast();
  const { draft, handleSendMessage } = chat;
  const currentFiles = useRef<Files | null>(null);
  const submitted = useRef(new WeakMap<Event, { revision: number; ids: string[] }>());
  const uploadedChips = useRef(new Map<string, UploadedChatAttachment>());
  const sending = useRef(false);
  const [uploading, setUploading] = useState<ReadonlySet<string>>();
  return <PromptInput multiple dropLabel={t('agentAttachFiles')} aria-disabled={locked}
    onDropCapture={e => { if (locked) { e.preventDefault(); e.stopPropagation(); } }}
    onSubmitCapture={e => submitted.current.set(e.nativeEvent, {
      revision: draft.getRevision(), ids: currentFiles.current?.files.map(file => file.id) ?? [],
    })}
    onSubmit={async (message, event) => {
      const submission = submitted.current.get(event.nativeEvent);
      if (locked || chat.loading || sending.current || !currentFiles.current || !submission || !message.text.trim()
        || (message.files.length && !notice.accepted)) throw new Error('composer unavailable');
      const { ids, revision } = submission;
      const selected = new Set(ids);
      for (const id of uploadedChips.current.keys()) {
        if (!selected.has(id)) uploadedChips.current.delete(id);
      }
      sending.current = true;
      try {
        if (ids.length) setUploading(selected);
        const uploaded = [];
        for (const [index, file] of message.files.entries()) {
          const id = ids[index];
          if (!currentFiles.current?.files.some(chip => chip.id === id)) throw new Error('attachment removed');
          const result = uploadedChips.current.get(id) ?? await uploadChatAttachment(null, file, t, language);
          uploadedChips.current.set(id, result);
          uploaded.push(result);
        }
        const remaining = new Set(currentFiles.current?.files.map(file => file.id));
        if (!currentFiles.current || ids.some(id => !remaining.has(id))) throw new Error('draft changed');
        const unique = [...new Map(uploaded.map(file => [file.id, file])).values()];
        if (!await handleSendMessage(event, { text: message.text, revision, attachments: toMessageAttachments(unique) })) {
          throw new Error('message not sent');
        }
        uploadedChips.current.clear();
        if (currentFiles.current?.files.some(file => !selected.has(file.id))) {
          ids.forEach(currentFiles.current.remove);
          throw new Error('new draft attachments');
        }
      } catch (error) {
        if (error instanceof ChatAttachmentUploadError) toast.error(error.message);
        throw error;
      } finally {
        sending.current = false;
        setUploading(undefined);
      }
    }}>
    <PromptInputAttachments>{file => <PromptInputAttachment data={file}
      status={uploading?.has(file.id) ? 'uploading' : undefined} statusMessage={t('chatAttachmentUploading')} />}</PromptInputAttachments>
    <InputGroupAddon align="inline-start"><AttachButton locked={locked} attachmentsRef={currentFiles} confirm={notice.confirm} /></InputGroupAddon>
    {children}
  </PromptInput>;
}
