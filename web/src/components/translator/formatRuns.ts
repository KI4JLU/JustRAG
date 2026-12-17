/* The pieces a formatted text is made of; a leaf, so every renderer and the language sampler can use it. */

/** A piece of readable text: where it is in the raw text, and how it reads. */
export interface TextRun {
  start: number;
  end: number;
  /** The text as it reads (entities and escapes resolved). */
  text: string;
  /** The raw characters for an edited text, in the format's syntax. */
  encode: (text: string) => string;
}

export interface RenderedText {
  /** The rendered document; each run is `<span data-run="i">`. */
  html: string;
  runs: TextRun[];
}

export function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

/** A run's span. */
export const runSpan = (index: number, text: string, className?: string): string =>
  `<span data-run="${index}"${className ? ` class="${className}"` : ''}>${escapeHtml(text)}</span>`;

/**
 * Where an image stood: the view loads no image (a pasted page's would mostly not resolve, and
 * other servers would learn of the text). `FormattedDocument` draws a labelled placeholder in it.
 */
export function imageSlot(name: string, source = ''): string {
  return `<span data-image="${escapeHtml(name)}"${source ? ` title="${escapeHtml(source)}"` : ''}></span>`;
}

/**
 * An image's name for its placeholder: its file name, without folders and query. Only a name with
 * an extension: the last part of a generated address (`…/@@images/image/page`) names nothing.
 */
export function imageName(source: string): string {
  let file = source.split(/[?#]/)[0].split('/').filter(Boolean).pop() ?? '';
  try {
    file = decodeURIComponent(file);
  } catch {
    // An undecodable name stays as written.
  }
  return /\.[a-z0-9]{2,5}$/i.test(file) ? file : '';
}
