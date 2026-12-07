import { useLayoutEffect, useRef } from 'react';
import type { ReactNode, RefObject } from 'react';
import { Paperclip } from 'lucide-react';
import {
  PromptInput, PromptInputAttachment, PromptInputAttachments, PromptInputButton, InputGroupAddon,
  usePromptInputAttachments,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { useChat } from '../../hooks/useChat';
import { useComposerUploads } from '../../hooks/useComposerUploads';
import { toMessageAttachments } from '../../utils/chatAttachments';

interface Props {
  chat: ReturnType<typeof useChat>;
  locked: boolean;
  children: ReactNode;
}

type Files = ReturnType<typeof usePromptInputAttachments>;

function AttachButton({ locked, attachmentsRef, sync }: {
  locked: boolean; attachmentsRef: RefObject<Files | null>; sync: (files: Files['files']) => void;
}) {
  const { t } = useTheme();
  const attachments = usePromptInputAttachments();
  useLayoutEffect(() => {
    attachmentsRef.current = attachments;
    if (!locked) sync(attachments.files);
    return () => { attachmentsRef.current = null; };
  }, [attachments, attachmentsRef, locked, sync]);
  return <PromptInputButton type="button" disabled={locked} aria-label={t('agentAttachFiles')} title={t('agentAttachFiles')}
    onClick={attachments.openFileDialog}><Paperclip aria-hidden="true" /></PromptInputButton>;
}

export function AgentComposerForm({ chat, locked, children }: Props) {
  const { t, language } = useTheme();
  const toast = useToast();
  const { draft, handleSendMessage } = chat;
  const { uploads, sync, readiness } = useComposerUploads(null, t, language);
  const currentFiles = useRef<Files | null>(null);
  const submitted = useRef(new WeakMap<Event, { revision: number; ready: ReturnType<typeof readiness>; count: number }>());
  return <PromptInput multiple dropLabel={t('agentAttachFiles')} aria-disabled={locked}
    onDropCapture={e => { if (locked) { e.preventDefault(); e.stopPropagation(); } }}
    onSubmitCapture={e => submitted.current.set(e.nativeEvent, { revision: draft.getRevision(), ready: readiness(), count: currentFiles.current?.files.length ?? 0 })}
    onSubmit={async (message, event) => {
      const submission = submitted.current.get(event.nativeEvent);
      if (locked || !currentFiles.current || !submission) throw new Error('composer unavailable');
      const { ready, revision, count } = submission;
      if (ready.uploading || ready.failed || ready.ids.length !== count) {
        toast.error(t(ready.failed ? 'chatAttachmentsRemoveFailed' : 'chatAttachmentsStillUploading'));
        throw new Error('attachments not ready');
      }
      const unique = [...new Map(ready.uploaded.map(file => [file.id, file])).values()];
      if (!await handleSendMessage(event, { text: message.text, revision, attachments: toMessageAttachments(unique) })) {
        throw new Error('message not sent');
      }
      const ids = new Set(ready.ids);
      if (currentFiles.current?.files.some(file => !ids.has(file.id))) {
        ids.forEach(currentFiles.current.remove);
        throw new Error('new draft attachments');
      }
    }}>
    <PromptInputAttachments>{file => {
      const upload = uploads[file.id];
      return <PromptInputAttachment data={file} status={upload?.status === 'done' ? undefined : upload?.status}
        statusMessage={upload?.status === 'error' ? upload.message : t('chatAttachmentUploading')} />;
    }}</PromptInputAttachments>
    <InputGroupAddon align="inline-start"><AttachButton locked={locked} attachmentsRef={currentFiles} sync={sync} /></InputGroupAddon>
    {children}
  </PromptInput>;
}
