import type { MessageAttachment } from '../../types';
import { previewKindOf } from '../../utils/previewKind';
import { fileBadge } from '../files/fileKinds';
import { formatSize } from '../files/filesModel';

const KIND_KEY: Record<NonNullable<ReturnType<typeof previewKindOf>>, string> = {
  pdf: 'fileKindDocument', document: 'fileKindDocument', markdown: 'fileKindDocument', text: 'fileKindText',
  spreadsheet: 'fileKindTable', image: 'fileKindImage', audio: 'fileKindAudio', video: 'fileKindVideo',
};

/** „Dokument · MD · 15 KB". */
export function fileMeta(file: MessageAttachment, t: (key: string) => string, language: 'de' | 'en') {
  const kind = previewKindOf({ name: file.name, type: file.mime });
  return [t(kind ? KIND_KEY[kind] : 'fileKindFile'), fileBadge(file), formatSize(file.size, language)].join(' · ');
}
