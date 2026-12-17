import DOMPurify from 'dompurify';
import { decodeEntities } from './languageSample';
import { escapeHtml, imageName, imageSlot, type RenderedText, type TextRun } from './formatRuns';

/**
 * Everything that is not text between tags: comments, doctypes, processing instructions, tags,
 * and the blocks whose content is code or not shown (script, style, template, title, textarea).
 */
const MARKUP =
  /<!--[\s\S]*?-->|<(script|style|noscript|template|title|textarea)\b[^>]*>[\s\S]*?<\/\1\s*>|<!\[CDATA\[[\s\S]*?\]\]>|<![^>]*>|<\?[\s\S]*?\?>|<\/?[A-Za-z][\w:.-]*(?:\s[^<>]*)?\/?>/gi;

/** What a pasted page may not bring along: styles for the whole app, forms, frames, plugins. */
const FORBID_TAGS = ['style', 'link', 'meta', 'base', 'form', 'input', 'button', 'select', 'textarea', 'iframe', 'frame', 'frameset', 'object', 'embed', 'audio', 'video', 'source', 'track'];

/** Text written back into HTML: the characters markup reads escaped; a non-breaking space as the original wrote it. */
function encoder(raw: string): (text: string) => string {
  const nbspEntity = /&nbsp;|&#160;|&#xa0;/i.test(raw);
  return (text) => {
    const escaped = text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    return nbspEntity ? escaped.replace(/\u00a0/g, '&nbsp;') : escaped;
  };
}

/** HTML or XML rendered, sanitised; the text between tags is editable. */
export function renderHtml(raw: string): RenderedText {
  const runs: TextRun[] = [];
  // The runs are marked under a name the pasted markup cannot know, so a `data-run` it brings
  // cannot pass for one of them (and edit other text).
  const mark = `data-run-${Math.random().toString(36).slice(2, 10)}`;
  let html = '';
  let at = 0;
  const text = (start: number, end: number): void => {
    const piece = raw.slice(start, end);
    if (!piece) return;
    const shown = decodeEntities(piece);
    if (!shown.trim()) {
      // A spacer like `<p>&nbsp;</p>` collapses, as it does in the translation: the model writes plain spaces.
      html += piece.replace(/&nbsp;|&#160;|&#xa0;|\u00a0/gi, ' ');
      return;
    }
    // The spaces around the text stay outside the run, in the raw text as they were.
    const lead = /^[ \t\r\n]*/.exec(piece)![0].length;
    const trail = /[ \t\r\n]*$/.exec(piece)![0].length;
    const core = piece.slice(lead, piece.length - trail);
    html += piece.slice(0, lead);
    runs.push({ start: start + lead, end: end - trail, text: decodeEntities(core), encode: encoder(core) });
    html += `<span ${mark}="${runs.length - 1}">${escapeHtml(decodeEntities(core))}</span>`;
    html += piece.slice(piece.length - trail);
  };
  for (const match of raw.matchAll(MARKUP)) {
    text(at, match.index);
    html += match[0];
    at = match.index + match[0].length;
  }
  text(at, raw.length);
  const clean = DOMPurify.sanitize(html, {
    // HTML only: an SVG `<image href>` would load what the image placeholders keep out.
    USE_PROFILES: { html: true },
    FORBID_TAGS,
    // The page's classes would meet the app's own (`hidden`, `collapse`, `container`): its styles are
    // not here anyway. Nothing that loads a resource stays.
    FORBID_ATTR: ['class', 'style', 'id', 'contenteditable', 'tabindex', 'autofocus', 'background', 'srcset', 'poster', 'ping'],
    ALLOW_DATA_ATTR: false,
    ADD_ATTR: [mark],
    RETURN_DOM_FRAGMENT: true,
  });
  for (const run of clean.querySelectorAll(`[${mark}]`)) {
    run.setAttribute('data-run', run.getAttribute(mark)!);
    run.removeAttribute(mark);
  }
  // No image is loaded: each becomes a placeholder named by its description or file name.
  for (const image of clean.querySelectorAll('img')) {
    const source = image.getAttribute('src') ?? '';
    const holder = document.createElement('span');
    holder.innerHTML = imageSlot(image.getAttribute('alt')?.trim() || imageName(source), source);
    image.replaceWith(holder.firstChild!);
  }
  const out = document.createElement('div');
  out.append(clean);
  return { html: out.innerHTML, runs };
}
