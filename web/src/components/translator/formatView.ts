/*
 * A text in a format (HTML, LaTeX, code) shown formatted: rendered as HTML in which every piece of
 * human-readable text is a span of its own (`data-run`), tied to the characters of the raw text it
 * came from. Editing a span changes only those characters, written back in the format's own
 * syntax; the tags, commands and code around it cannot be touched from the formatted view.
 */
import { renderCode } from './formatCode';
import { renderHtml } from './formatHtml';
import { katexReady, renderLatex } from './formatLatex';
import type { TextFormat } from './textFormat';
import { runSpan, type RenderedText, type TextRun } from './formatRuns';

export type { RenderedText, TextRun } from './formatRuns';
export { escapeHtml, runSpan } from './formatRuns';

/** Whether a format is rendered here (prose and markdown go to the markdown renderer). */
export const rendersHere = (format: TextFormat): boolean =>
  format.kind === 'html' || format.kind === 'latex' || format.kind === 'code';

const cache = new Map<string, RenderedText>();

/** The raw text as one editable run. */
function plain(raw: string): RenderedText {
  return { html: `<div class="whitespace-pre-wrap">${runSpan(0, raw)}</div>`, runs: [{ start: 0, end: raw.length, text: raw, encode: (text) => text }] };
}

/** `raw` rendered in its format. The last few answers are kept: both panes and every render ask. */
export function renderFormatted(raw: string, format: TextFormat): RenderedText {
  const key = `${format.kind}:${format.kind === 'code' ? format.language : katexReady()}:${raw}`;
  const known = cache.get(key);
  if (known) return known;
  let rendered: RenderedText;
  try {
    rendered =
      format.kind === 'html'
        ? renderHtml(raw)
        : format.kind === 'latex'
          ? renderLatex(raw)
          : format.kind === 'code'
            ? renderCode(raw, format.language)
            : plain(raw);
  } catch {
    // A text the renderer cannot read (nesting too deep for the stack) is shown as it is.
    rendered = plain(raw);
  }
  cache.set(key, rendered);
  if (cache.size > 6) cache.delete(cache.keys().next().value!);
  return rendered;
}

/**
 * The raw text with edited runs written back. Runs whose text did not change keep their raw
 * characters exactly; everything outside the runs is kept as it is.
 */
export function applyRunEdits(raw: string, runs: readonly TextRun[], edits: ReadonlyMap<number, string>): string {
  // In raw order: a renderer may show runs in another order (`\maketitle` puts the title before an
  // `\author` written first). A run overlapping one already written is left alone.
  const changed = [...edits]
    .map(([index, text]) => ({ run: runs[index], text }))
    .filter((edit): edit is { run: TextRun; text: string } => !!edit.run && edit.text !== edit.run.text)
    .sort((a, b) => a.run.start - b.run.start);
  let out = '';
  let at = 0;
  for (const { run, text } of changed) {
    if (run.start < at) continue;
    out += raw.slice(at, run.start) + run.encode(text);
    at = run.end;
  }
  return out + raw.slice(at);
}
