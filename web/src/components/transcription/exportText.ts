import { formatTimestamp, type SpeakerBlock } from './blocks';

/**
 * The plain text of a transcript, one paragraph per speaker block: `[hh:mm:ss] Name: text`, a blank
 * line between blocks, a line break at the end. The first export; the other formats are their own
 * area.
 */
export function transcriptText(
  blocks: readonly SpeakerBlock[],
  speakerName: (block: SpeakerBlock) => string,
): string {
  if (blocks.length === 0) return '';
  return `${blocks.map((block) => `[${formatTimestamp(block.start)}] ${speakerName(block)}: ${block.text}`).join('\n\n')}\n`;
}

/**
 * The transcript as a running record for Word and PDF: a line `[hh:mm:ss] Name:` (set bold by the
 * files), the block's text under it, a blank line between blocks.
 */
export function recordText(blocks: readonly SpeakerBlock[], speakerName: (block: SpeakerBlock) => string): string {
  return blocks.map((block) => `[${formatTimestamp(block.start)}] ${speakerName(block)}:\n${block.text}`).join('\n\n');
}

/** The transcript as Markdown: the title, then each block with its speaker in bold and its time. */
export function transcriptMarkdown(
  title: string,
  blocks: readonly SpeakerBlock[],
  speakerName: (block: SpeakerBlock) => string,
): string {
  const parts = blocks.map((block) => `**${speakerName(block)}** [${formatTimestamp(block.start)}]\n\n${block.text}`);
  return `# ${title}\n\n${parts.join('\n\n')}\n`;
}

/** A file's name for an audio file: its name without the extension, `extension` instead. */
export function fileNameWith(filename: string, extension: string): string {
  const dot = filename.lastIndexOf('.');
  const base = dot > 0 ? filename.slice(0, dot) : filename;
  return `${base.trim() || 'transkription'}.${extension}`;
}

/** The text file's name for an audio file: its name without the extension, `.txt` instead. */
export function textFileName(filename: string): string {
  return fileNameWith(filename, 'txt');
}

/** Hands a text to the browser as a download. */
export function downloadTextFile(name: string, text: string, type = 'text/plain'): void {
  downloadBlob(name, new Blob([text], { type: `${type};charset=utf-8` }));
}

/** Hands a file to the browser as a download. */
export function downloadBlob(name: string, blob: Blob): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  document.body.appendChild(link);
  link.click();
  link.remove();
  // Not at once: some browsers start the download after the click returns.
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
