import { escapeHtml, imageName, imageSlot, runSpan, type RenderedText, type TextRun } from './formatRuns';

/*
 * LaTeX shown as a readable document: sections, emphasis, lists, quotes, tables, figures and
 * footnotes as their HTML counterparts, math by KaTeX (loaded on first use), commands it does not
 * know shown muted as they are. The text between commands is editable and written back escaped.
 */

type Katex = typeof import('katex').default;
let katex: Katex | null = null;
let loading: Promise<void> | null = null;

/** Loads KaTeX once; resolves when math can be rendered. */
export function loadKatex(): Promise<void> {
  loading ??= Promise.all([import('katex'), import('katex/dist/katex.min.css')]).then(([module]) => {
    katex = module.default;
  });
  return loading;
}

export const katexReady = (): boolean => katex !== null;

const MUTED = 'text-on-surface-variant';
const SECTIONS: Record<string, string> = {
  part: 'h1', chapter: 'h1', section: 'h2', subsection: 'h3', subsubsection: 'h4', paragraph: 'h5', subparagraph: 'h6',
};
const INLINE: Record<string, string> = {
  textbf: 'strong', textit: 'em', emph: 'em', textsl: 'em', underline: 'u', texttt: 'code', textsuperscript: 'sup',
  textsubscript: 'sub', textsc: 'span', textrm: 'span', textsf: 'span', textnormal: 'span', text: 'span', mbox: 'span',
  hbox: 'span', textmd: 'span', textup: 'span',
};
const SYMBOLS: Record<string, string> = {
  ldots: '…', dots: '…', textellipsis: '…', LaTeX: 'LaTeX', LaTeXe: 'LaTeX2ε', TeX: 'TeX', textendash: '–',
  textemdash: '—', quad: '\u2003', qquad: '\u2003\u2003', textbackslash: '\\', S: '§', P: '¶', copyright: '©',
  textcopyright: '©', texteuro: '€', euro: '€', textdegree: '°', textregistered: '®', texttrademark: '™',
  textasciitilde: '~', textasciicircum: '^', textbar: '|', textless: '<', textgreater: '>', dag: '†', ddag: '‡',
  enspace: '\u2002', thinspace: '\u2009', textquotedblleft: '“', textquotedblright: '”', textquoteleft: '‘',
  textquoteright: '’', guillemotleft: '«', guillemotright: '»', today: new Date().toLocaleDateString(),
};
/** Declarations and layout commands without visible output; their arguments are skipped. */
const SILENT = new Set(
  'documentclass usepackage RequirePackage newcommand renewcommand providecommand newenvironment renewenvironment DeclareMathOperator setlength addtolength setcounter addtocounter vspace hspace vskip hskip noindent indent centering raggedright raggedleft small footnotesize scriptsize tiny normalsize large Large LARGE huge Huge bfseries itshape mdseries upshape rmfamily sffamily ttfamily slshape scshape normalfont clearpage newpage pagebreak nopagebreak linebreak smallskip medskip bigskip hline toprule midrule bottomrule cline cmidrule pagestyle thispagestyle pagenumbering label bibliographystyle graphicspath geometry hypersetup maketitle selectlanguage frenchspacing sloppy protect relax ignorespaces phantom hfill vfill null nocite index glossary'.split(' '),
);
/** Commands whose argument is shown as a muted reference. */
const REFERENCES = new Set('cite citep citet parencite textcite autocite footcite ref eqref autoref cref Cref pageref nameref'.split(' '));
/** Letters written by a command inside a word: `\ss`, `\o`, `\ae`. */
const LETTER_COMMANDS: Record<string, string> = { ss: 'ß', ae: 'æ', AE: 'Æ', oe: 'œ', OE: 'Œ', aa: 'å', AA: 'Å', o: 'ø', O: 'Ø', l: 'ł', L: 'Ł', i: 'ı', j: 'ȷ' };
const ACCENTS: Record<string, string> = { '"': '̈', "'": '́', '`': '̀', '^': '̂', '~': '̃', '=': '̄', '.': '̇', c: '̧', v: '̌', u: '̆', H: '̋', k: '̨' };
const MATH_ENVS = new Set('equation equation* align align* gather gather* multline multline* eqnarray eqnarray* displaymath math flalign flalign* alignat alignat*'.split(' '));
const VERBATIM_ENVS = new Set(['verbatim', 'verbatim*', 'lstlisting', 'minted', 'Verbatim', 'comment']);
const has = (map: Record<string, string>, key: string): boolean => Object.hasOwn(map, key);
/** Characters that end a run of text. */
const SPECIAL = new Set(['\\', '{', '}', '$', '%']);

/** Text written back into LaTeX: its special characters escaped, a non-breaking space as `~`. */
function encodeLatex(text: string): string {
  return text
    .replace(/\\/g, '\uE000')
    .replace(/([&%$#_{}])/g, '\\$1')
    .replace(/~/g, '\\textasciitilde{}')
    .replace(/\^/g, '\\textasciicircum{}')
    .replace(/\uE000/g, '\\textbackslash{}')
    .replace(/\u00a0/g, '~');
}

interface Context {
  table: boolean;
  list: 'ul' | 'ol' | 'dl' | null;
  itemOpen: boolean;
}

export function renderLatex(raw: string): RenderedText {
  const runs: TextRun[] = [];
  const footnotes: string[] = [];
  const titles: Record<'title' | 'author' | 'date', [number, number] | null> = { title: null, author: null, date: null };

  /** The index after the group that opens at `at` (`{` … `}` or `[` … `]`), braces nested. */
  const groupEnd = (at: number, limit: number): number => {
    const open = raw[at];
    let depth = 0;
    for (let i = at; i < limit; i++) {
      const c = raw[i];
      if (c === '\\') {
        i++;
        continue;
      }
      if (c === '{') depth++;
      else if (c === '}') depth--;
      if (open === '[' && c === ']' && depth === 0) return i + 1;
      if (open === '{' && depth === 0) return i + 1;
    }
    return limit;
  };
  const skipSpace = (at: number, limit: number): number => {
    while (at < limit && (raw[at] === ' ' || raw[at] === '\t' || (raw[at] === '\n' && !/^\n[ \t]*\n/.test(raw.slice(at, at + 4))))) at++;
    return at;
  };
  /** The command's arguments from `at`: optional ones skipped, `count` required ones as content ranges. */
  const args = (at: number, limit: number, count: number, spaces = true): { ranges: Array<[number, number]>; end: number; options: Array<[number, number]> } => {
    const ranges: Array<[number, number]> = [];
    const options: Array<[number, number]> = [];
    let i = at;
    if (raw[i] === '*') i++;
    while (ranges.length < count) {
      const next = spaces ? skipSpace(i, limit) : i;
      if (raw[next] === '[') {
        const end = groupEnd(next, limit);
        options.push([next + 1, end - 1]);
        i = end;
      } else if (raw[next] === '{') {
        const end = groupEnd(next, limit);
        ranges.push([next + 1, end - 1]);
        i = end;
      } else break;
    }
    // Optional arguments after the required ones (`\item`, `\\[2pt]` take theirs first).
    return { ranges, end: i, options };
  };
  /** All arguments that follow at once, without space: for commands this does not know. */
  const allArgs = (at: number, limit: number): { ranges: Array<[number, number]>; end: number } => {
    const ranges: Array<[number, number]> = [];
    let i = at;
    if (raw[i] === '*') i++;
    while (raw[i] === '{' || raw[i] === '[') {
      const end = groupEnd(i, limit);
      if (raw[i] === '{') ranges.push([i + 1, end - 1]);
      i = end;
    }
    return { ranges, end: i };
  };
  const findEnd = (name: string, from: number, limit: number): [number, number] => {
    const begin = `\\begin{${name}}`;
    const end = `\\end{${name}}`;
    let depth = 1;
    let i = from;
    while (i < limit) {
      const b = raw.indexOf(begin, i);
      const e = raw.indexOf(end, i);
      if (e === -1 || e >= limit) return [limit, limit];
      if (b !== -1 && b < e) {
        depth++;
        i = b + begin.length;
        continue;
      }
      depth--;
      if (depth === 0) return [e, e + end.length];
      i = e + end.length;
    }
    return [limit, limit];
  };
  const math = (tex: string, display: boolean): string => {
    if (!katex) return `<code class="${MUTED}">${escapeHtml(display ? `\\[${tex}\\]` : `$${tex}$`)}</code>`;
    return katex.renderToString(tex, { displayMode: display, throwOnError: false, output: 'html', strict: 'ignore', trust: false });
  };

  /** Reads the text from `at` to the next command, group, math or comment; returns the run's end. */
  const textRun = (at: number, limit: number, ctx: Context): number => {
    let i = at;
    let shown = '';
    while (i < limit) {
      const c = raw[i]!;
      if (c === '\n' && /^\n[ \t]*\n/.test(raw.slice(i, i + 64))) break;
      if (ctx.table && c === '&') break;
      if (c === '\\') {
        const next = raw[i + 1] ?? '';
        if ('&%$#_{} '.includes(next) && next !== '') {
          shown += next === ' ' ? ' ' : next;
          i += 2;
          continue;
        }
        if (next === ',' || next === ';' || next === ':' || next === '!' || next === '/' || next === '@') {
          shown += next === '!' || next === '/' || next === '@' ? '' : '\u2009';
          i += 2;
          continue;
        }
        if (has(ACCENTS, next) && /[A-Za-z{]/.test(raw[i + 2] ?? '')) {
          // `\"o`, `\"{o}`, `\c{c}`: a letter with its accent. Letter accents (`\c`, `\v`) only before a brace.
          const isLetterAccent = /[A-Za-z]/.test(next);
          if (raw[i + 2] === '{') {
            const end = groupEnd(i + 2, limit);
            shown += `${raw.slice(i + 3, end - 1)}${ACCENTS[next]}`.normalize('NFC');
            i = end;
            continue;
          }
          if (!isLetterAccent) {
            shown += `${raw[i + 2]}${ACCENTS[next]}`.normalize('NFC');
            i += 3;
            continue;
          }
        }
        const name = /^[A-Za-z]+/.exec(raw.slice(i + 1, i + 12))?.[0];
        if (name && has(LETTER_COMMANDS, name)) {
          shown += LETTER_COMMANDS[name];
          i += 1 + name.length;
          if (raw[i] === '{' && raw[i + 1] === '}') i += 2;
          else if (raw[i] === ' ') i += 1;
          continue;
        }
        break;
      }
      if (SPECIAL.has(c)) break;
      if (c === '~') shown += '\u00a0';
      else if (raw.startsWith('---', i)) {
        shown += '—';
        i += 3;
        continue;
      } else if (raw.startsWith('--', i)) {
        shown += '–';
        i += 2;
        continue;
      } else if (raw.startsWith('``', i)) {
        shown += '“';
        i += 2;
        continue;
      } else if (raw.startsWith("''", i)) {
        shown += '”';
        i += 2;
        continue;
      } else shown += c;
      i++;
    }
    return emitText(at, i, shown);
  };
  let html = '';
  const emitText = (start: number, end: number, shown: string): number => {
    if (end === start) return end;
    if (!shown.trim()) {
      html += shown.replace(/\n/g, ' ');
      return end;
    }
    // The spaces around the text stay outside the run: an edit keeps the line it starts on.
    const piece = raw.slice(start, end);
    const lead = /^[ \t\r\n]*/.exec(piece)![0].length;
    const trail = /[ \t\r\n]*$/.exec(piece)![0].length;
    const core = shown.slice(lead, shown.length - trail);
    html += shown.slice(0, lead).replace(/\n/g, ' ');
    runs.push({ start: start + lead, end: end - trail, text: core, encode: encodeLatex });
    html += runSpan(runs.length - 1, core);
    html += shown.slice(shown.length - trail).replace(/\n/g, ' ');
    return end;
  };
  /** Renders `from`–`to` into `html` and returns what was added. */
  const render = (from: number, to: number, ctx: Context): string => {
    const before = html.length;
    parse(from, to, ctx);
    const added = html.slice(before);
    html = html.slice(0, before);
    return added;
  };
  const inline = (range: [number, number] | undefined, ctx: Context): string => (range ? render(range[0], range[1], ctx) : '');

  const parse = (from: number, to: number, ctx: Context): void => {
    let i = from;
    while (i < to) {
      const c = raw[i]!;
      if (c === '%') {
        const end = raw.indexOf('\n', i);
        i = end === -1 || end > to ? to : end + 1;
        continue;
      }
      if (c === '\n' && /^\n[ \t]*\n/.test(raw.slice(i, i + 64))) {
        html += '</p><p>';
        while (i < to && /\s/.test(raw[i]!)) i++;
        continue;
      }
      if (c === '$') {
        const display = raw[i + 1] === '$';
        const open = display ? 2 : 1;
        let end = i + open;
        while (end < to && !(raw.startsWith(display ? '$$' : '$', end) && raw[end - 1] !== '\\')) end++;
        html += math(raw.slice(i + open, end), display);
        i = Math.min(to, end + open);
        continue;
      }
      if (c === '{') {
        const end = groupEnd(i, to);
        parse(i + 1, end - 1, ctx);
        i = end;
        continue;
      }
      if (c === '}') {
        i++;
        continue;
      }
      if (ctx.table && c === '&') {
        html += '</td><td>';
        i++;
        continue;
      }
      if (c === '\\') {
        const next = raw[i + 1] ?? '';
        if (next === '\\') {
          i += 2;
          if (raw[i] === '*') i++;
          if (raw[i] === '[') i = groupEnd(i, to);
          html += ctx.table ? '</td></tr><tr><td>' : '<br>';
          continue;
        }
        if (next === '[' || next === '(') {
          const close = next === '[' ? '\\]' : '\\)';
          const end = raw.indexOf(close, i + 2);
          const stop = end === -1 || end > to ? to : end;
          html += math(raw.slice(i + 2, stop), next === '[');
          i = Math.min(to, stop + 2);
          continue;
        }
        const name = /^[A-Za-z]+/.exec(raw.slice(i + 1, i + 40))?.[0];
        if (!name || has(LETTER_COMMANDS, name)) {
          const end = textRun(i, to, ctx);
          if (end === i) {
            // An escape the text reader does not take: `\-` (a hyphenation point) shows nothing, others their sign.
            if (next !== '-') html += escapeHtml(next);
            i += 2;
          } else i = end;
          continue;
        }
        i = command(name, i + 1 + name.length, to, ctx);
        continue;
      }
      const end = textRun(i, to, ctx);
      i = end === i ? i + 1 : end;
    }
  };

  const command = (name: string, at: number, to: number, ctx: Context): number => {
    if (name === 'begin') {
      const envEnd = groupEnd(at, to);
      const env = raw.slice(at + 1, envEnd - 1).trim();
      const [contentEnd, after] = findEnd(env, envEnd, to);
      environment(env, envEnd, contentEnd, ctx);
      return after;
    }
    if (name === 'end') return groupEnd(at, to);
    if (has(SECTIONS, name)) {
      const { ranges, end } = args(at, to, 1);
      const tag = SECTIONS[name];
      html += `</p><${tag}>${inline(ranges[0], ctx)}</${tag}><p>`;
      return end;
    }
    if (has(INLINE, name)) {
      const { ranges, end } = args(at, to, 1);
      const tag = INLINE[name];
      const extra = name === 'textsc' ? ' class="[font-variant:small-caps]"' : '';
      html += `<${tag}${extra}>${inline(ranges[0], ctx)}</${tag}>`;
      return end;
    }
    if (has(SYMBOLS, name)) {
      html += escapeHtml(SYMBOLS[name]!);
      if (raw[at] === '{' && raw[at + 1] === '}') return at + 2;
      return raw[at] === ' ' ? at + 1 : at;
    }
    if (name === 'item') {
      const option = raw[skipSpace(at, to)] === '[' ? skipSpace(at, to) : -1;
      const optionEnd = option === -1 ? at : groupEnd(option, to);
      const close = ctx.itemOpen ? (ctx.list === 'dl' ? '</dd>' : '</li>') : '';
      ctx.itemOpen = true;
      if (ctx.list === 'dl') {
        html += `${close}<dt class="font-semibold">${option === -1 ? '' : render(option + 1, optionEnd - 1, ctx)}</dt><dd class="ms-[1.5em]">`;
      } else if (ctx.list) {
        html += `${close}<li>${option === -1 ? '' : `<strong>${render(option + 1, optionEnd - 1, ctx)}</strong> `}`;
      } else {
        html += '<br>• ';
      }
      return optionEnd;
    }
    if (name === 'footnote' || name === 'thanks') {
      const { ranges, end } = args(at, to, 1);
      footnotes.push(inline(ranges[0], ctx));
      html += `<sup class="${MUTED}">${footnotes.length}</sup>`;
      return end;
    }
    if (name === 'href') {
      const { ranges, end } = args(at, to, 2);
      const url = ranges[0] ? raw.slice(ranges[0][0], ranges[0][1]).trim() : '';
      const safe = /^(?:https?:|mailto:)/i.test(url) ? ` href="${escapeHtml(url)}"` : '';
      html += `<a${safe}>${inline(ranges[1], ctx)}</a>`;
      return end;
    }
    if (name === 'url' || name === 'path') {
      const { ranges, end } = args(at, to, 1);
      html += `<code>${escapeHtml(ranges[0] ? raw.slice(ranges[0][0], ranges[0][1]) : '')}</code>`;
      return end;
    }
    if (REFERENCES.has(name)) {
      // A citation or reference: its key, muted, as a compiled document would show a number.
      const { ranges, end } = args(at, to, 1);
      const key = ranges[0] ? raw.slice(ranges[0][0], ranges[0][1]).trim() : '';
      html += `<span class="${MUTED}">[${escapeHtml(key)}]</span>`;
      return end;
    }
    if (name === 'includegraphics') {
      const { ranges, end } = args(at, to, 1);
      const file = ranges[0] ? raw.slice(ranges[0][0], ranges[0][1]).trim() : '';
      html += imageSlot(imageName(file), file);
      return end;
    }
    if (name === 'caption') {
      const { ranges, end } = args(at, to, 1);
      html += `<figcaption class="text-[0.9em] ${MUTED}">${inline(ranges[0], ctx)}</figcaption>`;
      return end;
    }
    if (name === 'title' || name === 'author' || name === 'date') {
      const { ranges, end } = args(at, to, 1);
      titles[name] = ranges[0] ?? null;
      return end;
    }
    if (name === 'maketitle') {
      // A `\maketitle` inside the title itself would draw the title forever.
      if (!makingTitle) {
        makingTitle = true;
        html += titleBlock(ctx);
        makingTitle = false;
      }
      return at;
    }
    if (name === 'and') {
      html += ', ';
      return at;
    }
    if (name === 'par' || name === 'newline') {
      html += name === 'par' ? '</p><p>' : '<br>';
      return at;
    }
    if (name === 'tableofcontents' || name === 'listoffigures' || name === 'listoftables' || name === 'printbibliography' || name === 'bibliography' || name === 'input' || name === 'include') {
      const { end, ranges } = name === 'tableofcontents' || name.startsWith('listof') || name === 'printbibliography' ? { end: at, ranges: [] } : args(at, to, 1);
      const what = ranges[0] ? raw.slice(ranges[0][0], ranges[0][1]) : '';
      html += `<span class="block ${MUTED}">\\${escapeHtml(name)}${what ? `{${escapeHtml(what)}}` : ''}</span>`;
      return end;
    }
    if (SILENT.has(name)) {
      const counts: Record<string, number> = { setlength: 2, addtolength: 2, setcounter: 2, addtocounter: 2, newenvironment: 3, renewenvironment: 3 };
      const { end } = counts[name] ? args(at, to, counts[name]!) : allArgs(at, to);
      return name === 'noindent' || name === 'centering' ? skipSpace(end, to) : end;
    }
    // A command this does not know: shown muted, its arguments' text as text.
    const { ranges, end } = allArgs(at, to);
    html += `<span class="${MUTED}">\\${escapeHtml(name)}</span>`;
    for (const range of ranges) html += inline(range, ctx);
    return end;
  };

  const environment = (env: string, from: number, to: number, ctx: Context): void => {
    const base = env.replace(/\*$/, '');
    if (MATH_ENVS.has(env)) {
      const tex = raw.slice(from, to);
      const aligned = /^(?:align|flalign|alignat|eqnarray)/.test(base) ? `\\begin{aligned}${tex.replace(/^\{[^}]*\}/, '')}\\end{aligned}` : base === 'gather' ? `\\begin{gathered}${tex}\\end{gathered}` : tex;
      html += `</p>${math(aligned.replace(/\\label\{[^}]*\}|\\nonumber|\\notag/g, ''), true)}<p>`;
      return;
    }
    if (VERBATIM_ENVS.has(env)) {
      if (env === 'comment') return;
      const body = raw.slice(from, to).replace(/^(?:\[[^\]]*\])?(?:\{[^}]*\})?\n?/, '');
      html += `</p><pre class="whitespace-pre-wrap font-mono text-[0.9em] ${MUTED}">${escapeHtml(body)}</pre><p>`;
      return;
    }
    if (base === 'itemize' || base === 'enumerate' || base === 'description') {
      const list = base === 'itemize' ? 'ul' : base === 'enumerate' ? 'ol' : 'dl';
      const inner: Context = { ...ctx, list, itemOpen: false, table: false };
      const start = raw[from] === '[' ? groupEnd(from, to) : from;
      const body = render(start, to, inner);
      const close = inner.itemOpen ? (list === 'dl' ? '</dd>' : '</li>') : '';
      html += `</p><${list}>${body}${close}</${list}><p>`;
      return;
    }
    if (base === 'tabular' || base === 'tabularx' || base === 'longtable' || base === 'array') {
      let start = from;
      // `tabular*` and `tabularx` take a width first; then `[pos]` and the column spec.
      if (env === 'tabular*' || base === 'tabularx') start = groupEnd(skipSpace(start, to), to);
      if (raw[skipSpace(start, to)] === '[') start = groupEnd(skipSpace(start, to), to);
      if (raw[skipSpace(start, to)] === '{') start = groupEnd(skipSpace(start, to), to);
      const body = render(start, to, { table: true, list: null, itemOpen: false })
        .replace(/<tr><td>\s*<\/td><\/tr>\s*$/, '')
        .replace(/<tr><td>\s*$/, '');
      html += `</p><div class="overflow-x-auto"><table><tbody><tr><td>${body}</td></tr></tbody></table></div><p>`;
      return;
    }
    const start = raw[from] === '[' ? groupEnd(from, to) : from;
    const body = render(start, to, { ...ctx, table: false });
    if (base === 'quote' || base === 'quotation' || base === 'verse') html += `</p><blockquote><p>${body}</p></blockquote><p>`;
    else if (base === 'center') html += `</p><div class="text-center"><p>${body}</p></div><p>`;
    else if (base === 'flushright') html += `</p><div class="text-end"><p>${body}</p></div><p>`;
    else if (base === 'figure' || base === 'table') html += `</p><figure class="my-[0.75em]">${body}</figure><p>`;
    else if (base === 'abstract') html += `</p><section class="my-[0.75em] text-[0.95em]"><h4>Abstract</h4><p>${body}</p></section><p>`;
    else if (base === 'document' || base === 'minipage' || base === 'flushleft') html += body;
    else html += `</p><div><span class="${MUTED}">\\begin{${escapeHtml(env)}}</span><p>${body}</p><span class="${MUTED}">\\end{${escapeHtml(env)}}</span></div><p>`;
  };

  let makingTitle = false;
  const titleBlock = (ctx: Context): string => {
    const part = (key: 'title' | 'author' | 'date', tag: string, className = ''): string =>
      titles[key] ? `<${tag}${className ? ` class="${className}"` : ''}>${inline(titles[key]!, ctx)}</${tag}>` : '';
    return `</p><header class="mb-[1em]">${part('title', 'h1')}${part('author', 'p', 'my-0')}${part('date', 'p', `my-0 ${MUTED}`)}</header><p>`;
  };

  // The document's body; its preamble only gives the title, author and date.
  const begin = raw.indexOf('\\begin{document}');
  const finish = raw.lastIndexOf('\\end{document}');
  const from = begin === -1 ? 0 : begin + '\\begin{document}'.length;
  const to = finish > from ? finish : raw.length;
  const ctx: Context = { table: false, list: null, itemOpen: false };
  // The preamble is read for its title, author and date; what it would show is not shown.
  if (begin !== -1) render(0, begin, ctx);
  parse(from, to, ctx);
  let body = `<p>${html}</p>`;
  if (footnotes.length > 0) {
    body += `<hr><ol class="text-[0.85em] ${MUTED}">${footnotes.map((note) => `<li>${note}</li>`).join('')}</ol>`;
  }
  // Runs of the preamble have no span: they keep their place in the list, and nothing edits them.
  return { html: body.replace(/<p>\s*<\/p>/g, ''), runs };
}
