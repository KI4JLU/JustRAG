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

/** The text file's name for an audio file: its name without the extension, `.txt` instead. */
export function textFileName(filename: string): string {
  const dot = filename.lastIndexOf('.');
  const base = dot > 0 ? filename.slice(0, dot) : filename;
  return `${base.trim() || 'transkription'}.txt`;
}

/** Hands a text to the browser as a download. */
export function downloadTextFile(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  document.body.appendChild(link);
  link.click();
  link.remove();
  // Not at once: some browsers start the download after the click returns.
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
