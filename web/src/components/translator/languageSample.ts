/*
 * What language detection looks at. A text of plain prose is sampled from its start. Program code
 * and markup are not: their keywords, tag and attribute names and identifiers are English by
 * convention, and their first characters are often nothing but markup, so a German page would
 * read as English. For those the sample is the human-readable prose inside them: the text between
 * tags, the readable attributes (`alt`, `title`, `placeholder`, `aria-label`, …), comments and
 * string literals. Nothing here knows a word of any language: prose is told from code by its
 * shape (words separated by spaces, or letters of a script written without spaces), so it works
 * for every language the translator offers.
 */

import { renderLatex } from './formatLatex';
import { detectFormat } from './textFormat';

/** A tag of HTML, XML or JSX: `<p>`, `</div>`, `<br/>`, `<my-element a="b">`. */
const TAG = /<\/?[A-Za-z][\w:.-]*(?:\s[^<>]*)?\/?>/g;
/** Blocks whose content is code or styling, never prose. */
const CODE_BLOCKS = /<(script|style|noscript|template)\b[^>]*>[\s\S]*?<\/\1\s*>/gi;
const HTML_COMMENT = /<!--[\s\S]*?-->/g;
/** Attributes whose value is read by people. */
const READABLE_ATTRIBUTE =
  /\s(?:alt|title|placeholder|aria-label|aria-description|label|summary|content)\s*=\s*(?:"([^"]*)"|'([^']*)')/gi;
/** Markdown fenced code blocks and inline code spans. */
const MD_FENCE = /^(```|~~~)[^\n]*\n[\s\S]*?^\1[ \t]*$/gm;
const MD_INLINE_CODE = /`[^`\n]+`/g;
/** Comments of the common languages: `//`, `#`, `--` and `%` line comments, block comments, docstrings. */
const LINE_COMMENT = /(?:^|[\s;])(?:\/\/+|#+|--|%)\s?(.*)$/gm;
const BLOCK_COMMENT = /\/\*+([\s\S]*?)\*+\//g;
const DOCSTRING = /("""|''')([\s\S]*?)\1/g;
/** String literals on one line, in double, single or back quotes. */
const STRING_LITERAL = /"((?:[^"\\\n]|\\.)*)"|'((?:[^'\\\n]|\\.)*)'|`((?:[^`\\]|\\.)*)`/g;

/** Signs that a line is code: statement ends, operators, calls, declarations. */
const CODE_LINE =
  /[;{}]\s*$|=>|[=!]==?|:=|\+=|&&|\|\||\w\(|^\s*(?:import|export|const|let|var|def|class|return|if|for|while|function|func|fn|package|public|private|#include|using|SELECT|INSERT|UPDATE)\b/;
/** Scripts written without spaces between words: one "word" may be a whole sentence. */
const UNSPACED_SCRIPT = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u;
const LETTER = /\p{L}/u;
/** A token that is code, not a word: operators, brackets, camelCase, snake_case, dotted names, digits in a name. */
const CODE_TOKEN = /[{}[\]<>=;$\\|&*+/@#`_~^]|\p{Ll}\p{Lu}|\p{L}\.\p{L}|\p{L}\d|\d\p{L}|::|->/u;
/** Punctuation that may stand around a word of prose. */
const WORD_EDGES = /^[\s"'„“”«»‚‘’(¿¡[]+|[\s"'„“”«»‚‘’),.;:!?…\]]+$/gu;

/**
 * Whether a text is program code or markup rather than prose: it keeps its form as typed, never
 * read as markdown. The last answer is kept, since the board asks on every render.
 */
let lastCodeCheck: { text: string; code: boolean } | null = null;
export function looksLikeCode(text: string): boolean {
  if (lastCodeCheck?.text === text) return lastCodeCheck.code;
  const body = text.replace(MD_FENCE, ' ').trim();
  const code = !!body && (hasMarkup(body) || hasCode(body.replace(CODE_BLOCKS, ' ')));
  lastCodeCheck = { text, code };
  return code;
}

/** Whether the text contains markup: two tags at least. */
function hasMarkup(text: string): boolean {
  return (text.match(TAG)?.length ?? 0) >= 2;
}

/** Whether most of the text's lines look like code. */
function hasCode(text: string): boolean {
  const lines = text.split('\n').filter((line) => line.trim());
  if (lines.length === 0) return false;
  // As `detectFormat` counts them: a keyword alone opens prose too („if you could …").
  const code = lines.filter((line) => CODE_LINE.test(line) && /[;{}()=[\]<>:$#]/.test(line)).length;
  return lines.length === 1 ? code === 1 && /[;{}()=]/.test(lines[0]!) : code / lines.length >= 0.3;
}

/** `&auml;`, `&#228;`, `&nbsp;` and the like as the characters they stand for. */
export function decodeEntities(text: string): string {
  if (!text.includes('&')) return text;
  if (typeof document !== 'undefined') {
    // A textarea's content is text, never parsed as markup: nothing in it runs or loads.
    const area = document.createElement('textarea');
    area.innerHTML = text;
    return area.value;
  }
  return text
    .replace(/&#(\d+);/g, (_, n: string) => String.fromCodePoint(Number(n)))
    .replace(/&#x([0-9a-f]+);/gi, (_, n: string) => String.fromCodePoint(parseInt(n, 16)))
    .replace(/&nbsp;/g, ' ')
    .replace(/&amp;/g, '&');
}

/**
 * How much prose a piece of text holds: the letters of its longest run of words, where a run is
 * two or more words in a row, or one word of a script written without spaces. 0 for code.
 */
export function proseWeight(text: string): number {
  let best = 0;
  let run = 0;
  let words = 0;
  const close = (): void => {
    if (words >= 2) best = Math.max(best, run);
    run = 0;
    words = 0;
  };
  for (const raw of text.split(/\s+/)) {
    const token = raw.replace(WORD_EDGES, '');
    if (!token || !LETTER.test(token) || CODE_TOKEN.test(token)) {
      close();
      continue;
    }
    const letters = [...token].filter((c) => LETTER.test(c)).length;
    run += letters;
    // A sentence of a script without spaces is one token: it counts as a run of its own.
    words += UNSPACED_SCRIPT.test(token) && letters >= 2 ? 2 : 1;
  }
  close();
  return best;
}

/** The pieces of human-readable text in markup: text between tags and readable attributes. */
function markupPieces(text: string): string[] {
  const stripped = text.replace(CODE_BLOCKS, ' ').replace(HTML_COMMENT, ' ');
  const pieces: string[] = [];
  for (const tag of stripped.match(TAG) ?? []) {
    for (const match of tag.matchAll(READABLE_ATTRIBUTE)) pieces.push(match[1] ?? match[2] ?? '');
  }
  pieces.push(...stripped.split(TAG));
  return pieces.flatMap((piece) => decodeEntities(piece).split('\n'));
}

/** The pieces of human-readable text in code: comments and string literals. */
function codePieces(text: string): string[] {
  const pieces: string[] = [];
  let rest = text.replace(BLOCK_COMMENT, (_, body: string) => {
    pieces.push(...body.split('\n').map((line) => line.replace(/^\s*\*+/, '')));
    return ' ';
  });
  rest = rest.replace(DOCSTRING, (_, _quote: string, body: string) => {
    pieces.push(...body.split('\n'));
    return ' ';
  });
  // Strings before line comments: a `#` or `//` inside a string (a URL, a colour) starts none.
  rest = rest.replace(STRING_LITERAL, (_, a?: string, b?: string, c?: string) => {
    pieces.push(...(a ?? b ?? c ?? '').split('\n'));
    return '""';
  });
  for (const match of rest.matchAll(LINE_COMMENT)) pieces.push(match[1] ?? '');
  return pieces;
}

/**
 * The text that tells the language of `text`, at most `max` characters: the start of plain prose
 * as it is; for code or markup the prose inside it, the longest runs of words first. A page whose
 * first heading or menu is English but whose body text is German is German: short pieces such as
 * headings, link texts and labels come last, so they do not decide the sample. Code or markup without
 * any prose gives `''`: there is nothing to tell its language by (its keywords would read as
 * English), so it is not detected at all — while typing, the prose usually comes later.
 */
export function languageSample(text: string, max: number): string {
  // The formatted source field hands over markdown: typed markup arrives escaped (`&lt;div&gt;`,
  // `\<div\>`, `snake\_case`). It is read as what was typed.
  const trimmed = unescapeMarkdown(text).trim();
  // Backticks are inline code only in prose: in code they open a template, whose text is prose.
  // Prose is told by the text around the spans (`getUser()` in a sentence does not make it code).
  const format = detectFormat(trimmed.replace(MD_INLINE_CODE, ' '));
  const prose = format.kind === 'plain' || format.kind === 'markdown';
  let body = trimmed.replace(MD_FENCE, ' ');
  if (prose) body = body.replace(MD_INLINE_CODE, ' ');
  if (!body.trim()) body = trimmed;
  // LaTeX: its commands are English; the text between them is what the document is written in.
  if (detectFormat(body).kind === 'latex') {
    try {
      return proseSample(renderLatex(body).runs.map((run) => run.text), max);
    } catch {
      // Nested too deep to read: nothing to tell the language by.
      return '';
    }
  }
  const markup = hasMarkup(body);
  const code = hasCode(markup ? body.replace(CODE_BLOCKS, ' ').replace(TAG, '\n') : body);
  if (!markup && !code) return clip(body === trimmed ? trimmed : body.replace(/\s+/g, ' ').trim(), max);

  // In code with markup in it (JSX, templates) the text between tags holds the code as well: its
  // lines that look like code are not prose.
  const between = markup ? markupPieces(body).filter((piece) => !code || !CODE_LINE.test(piece)) : [];
  const pieces = [...between, ...(code ? codePieces(body) : [])];
  return proseSample(pieces, max);
}

/** The pieces with prose in them, the most prose first, at most `max` characters; `''` for none. */
function proseSample(pieces: readonly string[], max: number): string {
  const seen = new Set<string>();
  const prose: Array<{ line: string; weight: number }> = [];
  for (const piece of pieces) {
    const line = piece.replace(/\s+/g, ' ').trim();
    const weight = line && !seen.has(line) ? proseWeight(line) : 0;
    if (weight < 4) continue;
    seen.add(line);
    prose.push({ line, weight });
  }
  // The most prose first; pieces of equal weight keep the order they come in (a stable sort).
  prose.sort((a, b) => b.weight - a.weight);
  return prose.length > 0 ? clip(prose.map((p) => p.line).join('\n'), max) : '';
}

/** Markdown's escapes undone: entities and backslash escapes, as the text was typed. */
export function unescapeMarkdown(text: string): string {
  const unslashed = text.replace(/\\([\\`*_{}[\]()#+\-.!<>|~&])/g, '$1');
  return /&(?:[a-z]+|#\d+|#x[0-9a-f]+);/i.test(unslashed) ? decodeEntities(unslashed) : unslashed;
}

/** At most `max` characters, cut after the last whole word where that keeps half of them. */
function clip(text: string, max: number): string {
  const chars = [...text];
  if (chars.length <= max) return text;
  const cut = chars.slice(0, max).join('');
  const space = Math.max(cut.lastIndexOf(' '), cut.lastIndexOf('\n'));
  return space > cut.length / 2 ? cut.slice(0, space).trimEnd() : cut;
}
