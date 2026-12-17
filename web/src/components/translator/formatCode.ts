import { proseWeight } from './languageSample';
import { escapeHtml, runSpan, type RenderedText, type TextRun } from './formatRuns';
import type { CodeLanguage } from './textFormat';

interface Syntax {
  line: string[];
  block: Array<[string, string]>;
  /** String delimiters, longest first. */
  strings: string[];
  keywords: ReadonlySet<string>;
}

const words = (list: string): ReadonlySet<string> => new Set(list.split(' '));
const C_LIKE_COMMENTS = { line: ['//'], block: [['/*', '*/']] as Array<[string, string]> };
const JS_WORDS =
  'const let var function return if else for while do switch case break continue new class extends import export from default async await try catch finally throw typeof instanceof in of this null undefined true false yield delete void static get set super';

const SYNTAX: Record<CodeLanguage | 'other', Syntax> = {
  python: { line: ['#'], block: [], strings: ['"""', "'''", '"', "'"], keywords: words('def class return if elif else for while in not and or is import from as with try except finally raise pass break continue lambda yield None True False self async await global nonlocal assert del print') },
  javascript: { ...C_LIKE_COMMENTS, strings: ['`', '"', "'"], keywords: words(JS_WORDS) },
  typescript: { ...C_LIKE_COMMENTS, strings: ['`', '"', "'"], keywords: words(`${JS_WORDS} interface type enum implements private public protected readonly as keyof never unknown string number boolean any`) },
  go: { ...C_LIKE_COMMENTS, strings: ['`', '"', "'"], keywords: words('package import func return if else for range switch case default break continue go defer select chan map struct interface type var const nil true false err') },
  java: { ...C_LIKE_COMMENTS, strings: ['"""', '"', "'"], keywords: words('public private protected static final class interface extends implements return if else for while do switch case break continue new this super null true false void int long double float boolean char String import package try catch finally throw throws') },
  csharp: { ...C_LIKE_COMMENTS, strings: ['"', "'"], keywords: words('using namespace public private protected internal static readonly class interface struct return if else for foreach while do switch case break continue new this base null true false void int long double float bool char string var async await try catch finally throw get set') },
  c: { ...C_LIKE_COMMENTS, strings: ['"', "'"], keywords: words('int long short char float double void unsigned signed struct union enum typedef static const return if else for while do switch case break continue sizeof NULL include define') },
  cpp: { ...C_LIKE_COMMENTS, strings: ['"', "'"], keywords: words('int long short char float double void bool auto struct class union enum typedef static const constexpr return if else for while do switch case break continue sizeof nullptr true false new delete namespace using template typename public private protected virtual override include define std') },
  php: { line: ['//', '#'], block: [['/*', '*/']], strings: ['"', "'"], keywords: words('function return if else elseif foreach for while echo print class public private protected static new null true false array use namespace require include') },
  ruby: { line: ['#'], block: [['=begin', '=end']], strings: ['"', "'"], keywords: words('def end class module return if elsif else unless while until for in do yield nil true false self require puts attr_accessor') },
  rust: { ...C_LIKE_COMMENTS, strings: ['"'], keywords: words('fn let mut pub struct enum impl trait use mod return if else match for while loop in break continue self Self true false None Some Ok Err') },
  shell: { line: ['#'], block: [], strings: ['"', "'"], keywords: words('if then else elif fi for in do done while case esac function return export local echo exit') },
  sql: { line: ['--'], block: [['/*', '*/']], strings: ["'", '"'], keywords: words('SELECT FROM WHERE INSERT INTO VALUES UPDATE SET DELETE CREATE TABLE ALTER DROP JOIN LEFT RIGHT INNER OUTER ON AS AND OR NOT NULL ORDER BY GROUP HAVING LIMIT select from where insert into values update set delete create table join on as and or not null order by group limit') },
  css: { line: [], block: [['/*', '*/']], strings: ['"', "'"], keywords: words('') },
  json: { line: [], block: [], strings: ['"'], keywords: words('true false null') },
  yaml: { line: ['#'], block: [], strings: ['"', "'"], keywords: words('true false null yes no') },
  other: { line: ['//', '#'], block: [['/*', '*/']], strings: ['"', "'", '`'], keywords: words('') },
};

const CODE = 'text-on-surface-variant';
const KEYWORD = 'text-primary';
const LITERAL = 'text-tertiary';
const PROSE = 'text-on-surface';

/** A comment's text written back: a line comment stays on its line, a block comment is not closed early. */
const lineEncoder = (text: string): string => text.replace(/\r?\n/g, ' ');
const blockEncoder = (close: string) => (text: string) => text.split(close).join(close.split('').join(' '));

/**
 * A string's content written back: its quote escaped where it is not already, `${` escaped in a
 * template, line breaks as `\n` in one-line strings. Backslashes are counted, so an escaped
 * backslash before a quote does not count as its escape, and an odd one at the end is doubled: it
 * would escape the closing quote or the `${…}` after the piece.
 */
function stringEncoder(quote: string): (text: string) => string {
  return (text) => {
    let out = '';
    let slashes = 0;
    for (let i = 0; i < text.length; i++) {
      const char = text[i]!;
      if (char === '\\') {
        slashes++;
        out += char;
        continue;
      }
      const escaped = slashes % 2 === 1;
      slashes = 0;
      if (!escaped && (text.startsWith(quote, i) || (quote === '`' && text.startsWith('${', i)))) {
        out += `\\${char}`;
        continue;
      }
      if (char === '\n' && quote.length === 1 && quote !== '`') {
        out += escaped ? 'n' : '\\n';
        continue;
      }
      out += char;
    }
    if (slashes % 2 === 1) return `${out}\\`;
    // A quote at the end would run into the closing `"""`.
    if (quote.length === 3 && out.endsWith(quote[0]!) && !out.endsWith(`\\${quote[0]}`)) return `${out.slice(0, -1)}\\${quote[0]}`;
    return out;
  };
}

/** Source code with its syntax coloured; comments and strings meant for people are editable. */
export function renderCode(raw: string, language: CodeLanguage | null): RenderedText {
  const syntax = SYNTAX[language ?? 'other'];
  const runs: TextRun[] = [];
  let html = '';
  let plain = '';
  const flushPlain = (): void => {
    if (!plain) return;
    html += plain
      .split(/(\b[A-Za-z_]\w*\b|\b\d[\d_.]*\b)/)
      .map((part, index) => {
        if (index % 2 === 0) return part ? `<span class="${CODE}">${escapeHtml(part)}</span>` : '';
        if (/^\d/.test(part)) return `<span class="${LITERAL}">${escapeHtml(part)}</span>`;
        return syntax.keywords.has(part) ? `<span class="${KEYWORD}">${escapeHtml(part)}</span>` : `<span class="${CODE}">${escapeHtml(part)}</span>`;
      })
      .join('');
    plain = '';
  };
  const run = (start: number, end: number, encode: (text: string) => string, className = PROSE): void => {
    if (start === end) return;
    runs.push({ start, end, text: raw.slice(start, end), encode });
    html += runSpan(runs.length - 1, raw.slice(start, end), className);
  };
  const code = (text: string, className = CODE): void => {
    if (text) html += `<span class="${className}">${escapeHtml(text)}</span>`;
  };

  // A template string: its text editable, each `${…}` kept as code between the pieces.
  const template = (from: number, to: number): void => {
    const firstRun = runs.length;
    const before = html;
    let at = from;
    let piece = from;
    while (at < to) {
      if (raw[at] === '\\') {
        at += 2;
        continue;
      }
      if (!raw.startsWith('${', at)) {
        at += 1;
        continue;
      }
      let depth = 0;
      let close = at + 2;
      for (; close < to; close++) {
        // An expression with strings, templates or comments in it is not read here: the whole
        // template stays as it is rather than a piece of code becoming text.
        if (/['"`]/.test(raw[close]!) || raw.startsWith('//', close) || raw.startsWith('/*', close)) {
          runs.length = firstRun;
          html = before;
          code(raw.slice(from, to), LITERAL);
          return;
        }
        if (raw[close] === '{') depth++;
        else if (raw[close] === '}' && depth-- === 0) break;
      }
      const after = Math.min(close + 1, to);
      if (piece < at) run(piece, at, stringEncoder('`'));
      code(raw.slice(at, after), LITERAL);
      at = after;
      piece = after;
    }
    if (piece < to) run(piece, to, stringEncoder('`'));
  };

  let i = 0;
  const lineStart = (at: number): boolean => at === 0 || raw[at - 1] === '\n' || /\s/.test(raw[at - 1]!);
  outer: while (i < raw.length) {
    for (const [open, close] of syntax.block) {
      if (!raw.startsWith(open, i)) continue;
      flushPlain();
      const end = raw.indexOf(close, i + open.length);
      const bodyEnd = end === -1 ? raw.length : end;
      code(open);
      run(i + open.length, bodyEnd, blockEncoder(close), `${PROSE} italic`);
      if (end !== -1) code(close);
      i = end === -1 ? raw.length : end + close.length;
      continue outer;
    }
    for (const marker of syntax.line) {
      // `#` starts a comment only where a word could start: not in `$#`, `a#b` or a colour in CSS.
      if (!raw.startsWith(marker, i) || (marker === '#' && !lineStart(i))) continue;
      flushPlain();
      const end = raw.indexOf('\n', i);
      const bodyEnd = end === -1 ? raw.length : end;
      const space = raw[i + marker.length] === ' ' ? 1 : 0;
      code(raw.slice(i, i + marker.length + space));
      run(i + marker.length + space, bodyEnd, lineEncoder, `${PROSE} italic`);
      i = bodyEnd;
      continue outer;
    }
    for (const quote of syntax.strings) {
      if (!raw.startsWith(quote, i)) continue;
      // A single quote between letters is an apostrophe in a word, not a string (`don't` in shell text).
      if (quote === "'" && /\w/.test(raw[i - 1] ?? '') && /\w/.test(raw[i + 1] ?? '')) continue;
      let end = i + quote.length;
      // Shell and YAML know no escapes in single quotes: a backslash is itself, and `\'` ends the string.
      const literal = quote === "'" && (language === 'shell' || language === 'yaml');
      // A template's `${…}` may hold strings and templates of its own: their quotes do not end it.
      // A template with any of them is not edited (`nested`).
      const interpolates = quote === '`' && language !== 'go';
      let depth = 0;
      let nested = false;
      while (end < raw.length && (depth > 0 || !raw.startsWith(quote, end))) {
        if (raw[end] === '\\' && !literal) end += 1;
        else if (quote.length === 1 && quote !== '`' && raw[end] === '\n') break;
        else if (interpolates && raw.startsWith('${', end)) {
          depth++;
          end += 1;
        } else if (depth > 0 && raw[end] === '{') depth++;
        else if (depth > 0 && raw[end] === '}') depth--;
        else if (depth > 0 && /['"`]/.test(raw[end]!)) {
          nested = true;
          const inner = raw[end];
          for (end += 1; end < raw.length && raw[end] !== inner; end++) if (raw[end] === '\\') end += 1;
        }
        end += 1;
      }
      const closed = raw.startsWith(quote, end);
      flushPlain();
      const contentStart = i + quote.length;
      const content = raw.slice(contentStart, end);
      code(quote, LITERAL);
      // SQL doubles its quotes, and Go raw strings and literal ones have no escapes: such strings stay as they are.
      const readOnly = literal || language === 'sql' || (language === 'go' && quote === '`') || nested;
      if (readOnly || proseWeight(content) < 4) code(content, LITERAL);
      else if (quote === '`' && language !== 'go') template(contentStart, end);
      else run(contentStart, end, stringEncoder(quote));
      if (closed) code(quote, LITERAL);
      i = closed ? end + quote.length : end;
      continue outer;
    }
    plain += raw[i];
    i += 1;
  }
  flushPlain();
  return { html: `<pre class="m-0 whitespace-pre-wrap break-words font-mono text-[0.9em]">${html}</pre>`, runs };
}
