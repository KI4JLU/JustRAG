import { TRANSCRIPTION_EXTENSIONS, TRANSCRIPTION_MIME_TYPES } from './types';

export type FileCheck = 'ok' | 'unsupported' | 'tooLarge';

/** The file name's extension in lower case; empty without one. */
function extensionOf(name: string): string {
  const dot = name.lastIndexOf('.');
  return dot < 0 ? '' : name.slice(dot + 1).toLowerCase();
}

/**
 * A file passes when its MIME type or its extension (case-insensitive) is one the queue takes and
 * it is at most `maxBytes` large, the limit included. The server checks again.
 */
export function checkFile(file: { name: string; type: string; size: number }, maxBytes: number): FileCheck {
  const supported =
    (TRANSCRIPTION_MIME_TYPES as readonly string[]).includes(file.type) ||
    (TRANSCRIPTION_EXTENSIONS as readonly string[]).includes(extensionOf(file.name));
  if (!supported) return 'unsupported';
  return file.size > maxBytes ? 'tooLarge' : 'ok';
}

/** Two files are the same one when name, size and modification time match. */
export function fileKey(file: { name: string; size: number; lastModified: number }): string {
  return `${file.name}\u0000${file.size}\u0000${file.lastModified}`;
}

/** `"12.5 MB"`: binary units, one decimal from a megabyte on. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`;
}

/** The limit in whole megabytes, for a sentence ("up to 500 MB"). */
export function limitMegabytes(bytes: number): number {
  return Math.floor(bytes / (1024 * 1024));
}
