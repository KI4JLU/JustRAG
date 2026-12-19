import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent, ReactNode, RefObject } from 'react';
import {
  PromptInput, PromptInputAttachment, PromptInputAttachments, InputGroupAddon,
  PromptInputActionMenu, PromptInputActionMenuTrigger, PromptInputActionMenuContent, PromptInputActionAddAttachments,
  usePromptInputAttachments,
} from '@ki4jlu/design-system';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { ComposerDraft } from '../../hooks/composerDraft';
import type { MessageAttachment } from '../../types';
import { useUploadStorageNotice } from '../../hooks/useUploadStorageNotice';
import { ChatAttachmentUploadError, toMessageAttachments, uploadChatAttachment, type UploadedChatAttachment } from '../../utils/chatAttachments';

/** What the composer sends: the draft's text at its revision, and the uploaded files. */
export interface AgentComposerSubmission {
  text: string;
  revision: number;
  attachments: MessageAttachment[];
}

/** Sends a submission; false (or a throw) keeps the draft and its files for another try. */
export type AgentComposerSend = (event: FormEvent, submission: AgentComposerSubmission) => Promise<boolean>;

interface Props {
  draft: ComposerDraft;
  /** A message is on its way: the composer waits (the chat's `loading`). */
  busy?: boolean;
  onSend: AgentComposerSend;
  locked: boolean;
  /** The + menu and dropping files only (an open question keeps the text field). */
  attachLocked?: boolean;
  /** Measures the + group for the textarea's notch (useComposerNotch). */
  actionsRef: (el: HTMLDivElement | null) => void | (() => void);
  /** Entries of the + menu above „attach files" (the skills). */
  leadingMenuItems?: ReactNode;
  /** Further entries of the + menu, below „attach files" (the topic). */
  menuItems?: ReactNode;
  /** Chips before the files in the attachment row (the chosen skill). */
  leading?: ReactNode;
  /** Where the focus goes when the + menu closes (default: back to its button). */
  onMenuCloseAutoFocus?: (event: Event) => void;
  /** While the agent's question is open the submit answers it (the drawer's next or send) instead of sending a message. */
  onAnswer?: () => void;
  /** The topics attached to the message, before the files (AgentTopicChip). */
  topicChips?: ReactNode;
  children: ReactNode;
}

type Files = ReturnType<typeof usePromptInputAttachments>;

/** Files and the chosen skill in one row; the divider under it only with files, as the chip alone is drawn. */
function AttachmentRow({ leading, uploading }: { leading?: ReactNode; uploading?: ReadonlySet<string> }) {
  const { t } = useTheme();
  const { files } = usePromptInputAttachments();
  return <PromptInputAttachments leading={leading} separated={files.length > 0 || leading != null}
    className="order-first basis-full flex-nowrap overflow-x-auto px-3 pt-3">{file => <PromptInputAttachment data={file} className="shrink-0"
    status={uploading?.has(file.id) ? 'uploading' : undefined} statusMessage={t('chatAttachmentUploading')} />}</PromptInputAttachments>;
}

function AttachButton({ locked, attachmentsRef, confirm, leadingMenuItems, menuItems, onMenuCloseAutoFocus }: {
  locked: boolean; attachmentsRef: RefObject<Files | null>; confirm: () => Promise<boolean>; leadingMenuItems?: ReactNode; menuItems?: ReactNode;
  onMenuCloseAutoFocus?: (event: Event) => void;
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
  // The same + menu as the topic chat's composer.
  return <PromptInputActionMenu>
    <PromptInputActionMenuTrigger className="size-10" disabled={locked} title={t('attachFiles')} aria-label={t('attachFiles')} />
    <PromptInputActionMenuContent align="start" onCloseAutoFocus={onMenuCloseAutoFocus}>
      {leadingMenuItems}
      <PromptInputActionAddAttachments label={t('agentAttachMenu')} />
      {menuItems}
    </PromptInputActionMenuContent>
  </PromptInputActionMenu>;
}

export function AgentComposerForm({ draft, busy = false, onSend, locked, attachLocked = locked, actionsRef, leadingMenuItems, menuItems, leading, onMenuCloseAutoFocus, onAnswer, topicChips, children }: Props) {
  const { t, language } = useTheme();
  const { user } = useAuth();
  const notice = useUploadStorageNotice(user.id, 'agent');
  const toast = useToast();
  const currentFiles = useRef<Files | null>(null);
  const submitted = useRef(new WeakMap<Event, { revision: number; ids: string[]; text: string }>());
  const uploadedChips = useRef(new Map<string, UploadedChatAttachment>());
  const sending = useRef(false);
  const [uploading, setUploading] = useState<ReadonlySet<string>>();
  return <PromptInput multiple dropLabel={t('agentAttachFiles')} aria-disabled={locked}
    onDropCapture={e => { if (attachLocked) { e.preventDefault(); e.stopPropagation(); } }}
    onSubmitCapture={e => {
      // An answer never goes through PromptInput: it would wait for the draft's files and then clear them.
      if (onAnswer) {
        e.preventDefault();
        e.stopPropagation();
        onAnswer();
        return;
      }
      submitted.current.set(e.nativeEvent, {
      // The draft, not the field: the field leaves out a chosen skill's `/<command> `.
      revision: draft.getRevision(), ids: currentFiles.current?.files.map(file => file.id) ?? [], text: draft.get(),
      });
    }}
    onSubmit={async (message, event) => {
      const submission = submitted.current.get(event.nativeEvent);
      if (locked || busy || sending.current || !currentFiles.current || !submission || !submission.text.trim()
        || (message.files.length && !notice.accepted)) throw new Error('composer unavailable');
      const { ids, revision, text } = submission;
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
        if (!await onSend(event, { text, revision, attachments: toMessageAttachments(unique) })) {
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
    <AttachmentRow leading={topicChips || leading ? <>{topicChips}{leading}</> : undefined} uploading={uploading} />
    <InputGroupAddon align="inline-start" ref={actionsRef} className="absolute bottom-1 left-3 p-0">
      <AttachButton locked={attachLocked} attachmentsRef={currentFiles} confirm={notice.confirm} leadingMenuItems={leadingMenuItems} menuItems={menuItems} onMenuCloseAutoFocus={onMenuCloseAutoFocus} />
    </InputGroupAddon>
    {children}
  </PromptInput>;
}
