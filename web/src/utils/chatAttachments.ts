import axios from 'axios';
import type { PromptInputMessage } from '@ki4jlu/design-system';
import { notifyLibraryChanged, uploadLibraryFile } from '../hooks/useLibraryFiles';
import { API_BASE_URL } from '../api';
import { userErrorMessage } from './userErrors';
import type { MessageAttachment, InjectionDetail } from '../types';

/**
 * Chat attachments as context (backend: POST /api/kb/{id}/chat/attachments,
 * API.md § Chat). Files attached in the composer are uploaded as soon as they
 * are attached (useComposerUploads); their ids go with the message as
 * `attachmentIds`.
 */

/** One file of the composer, as the design system's PromptInput hands it over. */
export type ComposerFile = PromptInputMessage['files'][number];

/** 201 body of the upload endpoint. */
export interface UploadedChatAttachment {
  id: string;
  name: string;
  mime: string;
  size: number;
  tokens?: number;
  /** The library file's screening verdict, as on the message history (Atlas#246). */
  injectionFlag?: boolean;
  injectionDetail?: InjectionDetail;
}

type Translator = (key: string) => string;

/** A failed upload, with a message ready to show for that file. */
export class ChatAttachmentUploadError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ChatAttachmentUploadError';
  }
}

/**
 * The user-facing reason an upload of `name` failed (F-06b), from the error
 * code and status the endpoint documents (API.md § Chat).
 */
export function chatAttachmentErrorMessage(err: unknown, name: string, t: Translator, locale = 'de'): string {
  return userErrorMessage(err, t, { name, fallbackKey: 'errorUploadFailed', locale });
}

/*
 * A library file dropped into the composer becomes a chip like any file, but
 * its bytes are a short reference instead of the file: uploading it would
 * copy bytes the user already has (and could hit the quota, which is checked
 * before the content hash). The upload step sees the reference and attaches
 * the library file by id (`{"userFileId"}` on the same route) instead.
 */
// A per-page-load secret in the reference: a real file the user picks can
// never be mistaken for one, whatever it contains.
const LIBRARY_REF_PREFIX = `JLU-LIBRARY-REF ${crypto.randomUUID()}\n`;
const LIBRARY_REF_MAX_BYTES = 160;
// The chip's type: a generic file, so the composer previews no picture or
// PDF from the reference bytes (the sent message shows the real type).
const LIBRARY_REF_TYPE = 'application/octet-stream';

/** A File that stands for the caller's library file `id` in the composer. */
export function libraryRefFile(file: { id: string; name: string }): File {
    return new File([LIBRARY_REF_PREFIX + file.id], file.name, { type: LIBRARY_REF_TYPE });
}

/** The library file id a composer chip stands for, or null for a real file. */
async function libraryRefOf(blob: Blob): Promise<string | null> {
    if (blob.size > LIBRARY_REF_MAX_BYTES) return null;
    const text = await blob.text();
    return text.startsWith(LIBRARY_REF_PREFIX) ? text.slice(LIBRARY_REF_PREFIX.length).trim() : null;
}

/** Turns a composer file (a data or blob URL) back into a File to upload. */
async function partToFile(part: ComposerFile): Promise<File> {
  const blob = await (await fetch(part.url)).blob();
  return new File([blob], part.filename || 'attachment', { type: part.mediaType || blob.type });
}

/**
 * Uploads one composer file. Rejects with a ChatAttachmentUploadError whose
 * message says why the file was refused.
 */
export async function uploadChatAttachment(kbId: string | null, part: ComposerFile, t: Translator, locale = 'de'): Promise<UploadedChatAttachment> {
  const name = part.filename || 'attachment';
  try {
    const file = await partToFile(part);
    if (kbId === null) {
      const uploaded = await uploadLibraryFile(file);
      notifyLibraryChanged();
      return uploaded;
    }
    const libraryId = await libraryRefOf(file);
    if (libraryId) {
      const res = await axios.post<UploadedChatAttachment>(`${API_BASE_URL}/api/kb/${kbId}/chat/attachments`, { userFileId: libraryId });
      return res.data;
    }
    const fd = new FormData();
    fd.append('file', file, name);
    const res = await axios.post<UploadedChatAttachment>(`${API_BASE_URL}/api/kb/${kbId}/chat/attachments`, fd);
    return res.data;
  } catch (err) {
    throw new ChatAttachmentUploadError(chatAttachmentErrorMessage(err, name, t, locale));
  }
}

/** The chip data of a message for the uploaded files. */
export function toMessageAttachments(uploaded: UploadedChatAttachment[]): MessageAttachment[] {
  return uploaded.map(u => ({
    userFileId: u.id, name: u.name, mime: u.mime, size: u.size,
    ...(u.injectionFlag ? { injectionFlag: true, injectionDetail: u.injectionDetail } : {}),
  }));
}
