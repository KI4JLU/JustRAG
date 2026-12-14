import type { RequestFormat } from './types';

/*
 * What a text is written in: plain prose, Markdown, HTML (or XML), LaTeX, or the source code of a
 * programming language. Told by the text's shape alone, without asking the model, so it is known on
 * every keystroke. The formatted view renders each format, and the request names it.
 */

export const CODE_LANGUAGES = [
  'python', 'javascript', 'typescript', 'go', 'java', 'csharp', 'c', 'cpp', 'php', 'ruby', 'rust',
  'shell', 'sql', 'css', 'json', 'yaml',
] as const;
export type CodeLanguage = (typeof CODE_LANGUAGES)[number];

export type TextFormat =
  | { kind: 'plain' }
  | { kind: 'markdown' }
  | { kind: 'html'; xml: boolean }
  | { kind: 'latex' }
  | { kind: 'code'; language: CodeLanguage | null };

/** The name a format goes by, in every language. */
export function formatName(format: TextFormat): string | null {
  switch (format.kind) {
    case 'plain':
      return null;
    case 'markdown':
      return 'Markdown';
    case 'html':
      return format.xml ? 'XML' : 'HTML';
    case 'latex':
      return 'LaTeX';
    case 'code':
      return format.language ? CODE_NAMES[format.language] : 'Code';
  }
}

const CODE_NAMES: Record<CodeLanguage, string> = {
  python: 'Python', javascript: 'JavaScript', typescript: 'TypeScript', go: 'Go', java: 'Java', csharp: 'C#',
  c: 'C', cpp: 'C++', php: 'PHP', ruby: 'Ruby', rust: 'Rust', shell: 'Shell', sql: 'SQL', css: 'CSS',
  json: 'JSON', yaml: 'YAML',
};

/** Whether a format is shown in the markdown field: prose with or without markdown in it. */
export const isProse = (format: TextFormat): boolean => format.kind === 'plain' || format.kind === 'markdown';

/** A tag of HTML, XML or JSX: `<p>`, `</div>`, `<br/>`, `<my-element a="b">`. */
const TAG = /<\/?[A-Za-z][\w:.-]*(?:\s[^<>]*)?\/?>/g;
const MD_FENCE = /^(```|~~~)[^\n]*\n[\s\S]*?^\1[ \t]*$/gm;
const CODE_BLOCKS = /<(script|style|noscript|template)\b[^>]*>[\s\S]*?<\/\1\s*>/gi;

/** LaTeX's own commands: a document, or two of the commands every LaTeX text uses. */
const LATEX_DOCUMENT = /\\documentclass\b|\\begin\{document\}/;
const LATEX_COMMAND =
  /\\(?:(?:sub)*section|chapter|paragraph|begin|end|textbf|textit|emph|item|cite|label|ref|usepackage|footnote|caption|maketitle|title|author|includegraphics|href|url|frac|newcommand)\*?(?=[{[\s\\]|$)/g;

/** Signs that a line is code: statement ends, operators, calls, declarations. */
const CODE_LINE =
  /[;{}]\s*$|=>|[=!]==?|:=|\+=|&&|\|\||\w\(|^\s*(?:import|export|const|let|var|def|class|return|if|for|while|function|func|fn|package|public|private|#include|using|SELECT|INSERT|UPDATE)\b/;

/** Markdown's marks: headings, lists, quotes, emphasis, links, fences, tables. */
const MARKDOWN =
  /^#{1,6}[ \t]+\S|^[ \t]*[-*+][ \t]+\S|^[ \t]*\d+[.)][ \t]+\S|^>[ \t]?\S|\*\*[^*\n]+\*\*|__[^_\n]+__|\[[^\]\n]+\]\([^)\n]+\)|^(```|~~~)|^\|.+\|[ \t]*$/m;

/** Each language's telltales, by weight. The best score wins; ties go to the first. */
const LANGUAGE_SIGNS: Array<[CodeLanguage, Array<[RegExp, number]>]> = [
  ['php', [[/<\?php\b/, 10], [/\$\w+\s*(?:=|->)/, 2], [/\becho\s/, 1]]],
  ['python', [[/^[ \t]*def \w+\(.*\)\s*(?:->\s*[\w[\], .]+)?:[ \t]*$/m, 4], [/^[ \t]*(?:from \w[\w.]* )?import \w[\w.]*(?: as \w+)?[ \t]*$/m, 2], [/\bself\./, 2], [/\belif\b/, 3], [/"""|'''/, 2], [/\bprint\(/, 1], [/^[ \t]*class \w+(?:\(.*\))?:[ \t]*$/m, 3], [/\bNone\b|\bTrue\b|\bFalse\b/, 1]]],
  ['typescript', [[/\binterface \w+\s*\{/, 3], [/\btype \w+\s*=/, 3], [/:\s*(?:string|number|boolean|void|unknown)\b/, 3], [/\bimport .+ from ['"]/, 1], [/=>/, 1]]],
  ['javascript', [[/\b(?:const|let|var) \w+\s*=/, 2], [/\bfunction\s*\w*\(/, 2], [/=>/, 1], [/\bconsole\.\w+\(/, 3], [/\bdocument\.|\bwindow\./, 2], [/\brequire\(['"]/, 2], [/\bimport .+ from ['"]/, 2], [/\bexport (?:default|const|function)\b/, 2]]],
  ['go', [[/^package \w+[ \t]*$/m, 5], [/\bfunc (?:\(\w+ \*?\w+\) )?\w+\(/, 4], [/:=/, 2], [/\bfmt\.\w+\(/, 3], [/\berr != nil\b/, 4]]],
  ['rust', [[/\bfn \w+\(/, 3], [/\blet mut\b/, 4], [/\bimpl\b/, 3], [/\bprintln!\(/, 4], [/->\s*\w+\s*\{/, 1], [/\buse \w+::/, 3]]],
  ['java', [[/\bpublic (?:static )?(?:class|void|final)\b/, 3], [/\bSystem\.out\.print/, 5], [/\bprivate (?:static )?(?:final )?\w+ \w+/, 2], [/@Override\b/, 3], [/^import java\./m, 5]]],
  ['csharp', [[/^using System[\w.]*;/m, 5], [/\bnamespace \w[\w.]*/, 3], [/\bConsole\.Write/, 5], [/\bpublic (?:async )?\w+ \w+\s*\{\s*get;/, 4], [/\bvar \w+ = new\b/, 2]]],
  ['cpp', [[/#include <(?:iostream|vector|string|map|memory)>/, 5], [/\bstd::/, 4], [/\bcout\s*<</, 4], [/\btemplate\s*</, 3]]],
  ['c', [[/#include <\w+\.h>/, 4], [/\bprintf\(/, 2], [/\bint main\(/, 3], [/\bmalloc\(/, 3]]],
  ['ruby', [[/^[ \t]*def \w+[?!]?(?:\(.*\))?[ \t]*$/m, 3], [/^[ \t]*end[ \t]*$/m, 2], [/\bputs\b/, 3], [/\.each do \|/, 4], [/\brequire ['"]/, 2]]],
  ['shell', [[/^#!\/(?:usr\/)?bin\/(?:env )?(?:ba|z)?sh/m, 8], [/^[ \t]*(?:echo|export|cd|sudo|apt|brew|npm|git|curl)\s/m, 2], [/\$\(|\$\{?\w+\}?/, 1], [/^[ \t]*fi\s*$|^[ \t]*done[ \t]*$/m, 3]]],
  ['sql', [[/\b(?:SELECT|INSERT INTO|UPDATE|DELETE FROM|CREATE TABLE|ALTER TABLE)\b/i, 4], [/\bFROM \w+/i, 2], [/\bWHERE\b/i, 2]]],
  ['css', [[/^[^{}\n]+\{[ \t]*$/m, 1], [/^[ \t]*[\w-]+\s*:\s*[^;\n]+;[ \t]*$/m, 2], [/@media\b|@import\b|:root\b/, 3]]],
  ['yaml', [[/^---[ \t]*$/m, 2], [/^[\w-]+:\s*(?:\S.*)?$/m, 1], [/^[ \t]+- [\w-]+:/m, 3]]],
];

/** The programming language of code, or `null` when none stands out. */
export function codeLanguage(text: string): CodeLanguage | null {
  const trimmed = text.trim();
  if (/^[{[]/.test(trimmed)) {
    try {
      JSON.parse(trimmed);
      return 'json';
    } catch {
      // Not JSON: something else that starts with a bracket.
    }
  }
  let best: CodeLanguage | null = null;
  let bestScore = 0;
  for (const [language, signs] of LANGUAGE_SIGNS) {
    const score = signs.reduce((sum, [sign, weight]) => sum + (sign.test(text) ? weight : 0), 0);
    if (score > bestScore) {
      best = language;
      bestScore = score;
    }
  }
  return bestScore >= 3 ? best : null;
}

function hasCode(text: string): boolean {
  const lines = text.split('\n').filter((line) => line.trim());
  if (lines.length === 0) return false;
  // A keyword alone opens prose too („if you could …"): a line counts once it has code's punctuation.
  const code = lines.filter((line) => CODE_LINE.test(line) && /[;{}()=[\]<>:$#]/.test(line)).length;
  return lines.length === 1 ? code === 1 && /[;{}()=]/.test(lines[0]!) : code / lines.length >= 0.3;
}

/**
 * YAML: most lines are `key: value` or list items, and it nests (a key alone on its line with
 * indented lines below) or starts with `---`. A few lines of „Datum: …", „Ort: …" stay prose.
 */
function isYaml(text: string): boolean {
  const lines = text.split('\n').filter((line) => line.trim() && !line.trim().startsWith('#'));
  if (lines.length < 3 || /[{};]/.test(text)) return false;
  const keyed = lines.filter((line) => /^\s*(?:- )?[\w.-]+:(?:\s|$)/.test(line) || /^\s*- \S/.test(line)).length;
  const nests = /^(?:---\s*$|[\w.-]+:\s*\n[ \t]+\S)/m.test(text);
  return nests && keyed / lines.length >= 0.8;
}

let lastDetection: { text: string; format: TextFormat } | null = null;

/** The format of `text`. The last answer is kept, since the board asks on every render. */
export function detectFormat(text: string): TextFormat {
  if (lastDetection?.text === text) return lastDetection.format;
  const format = detect(text);
  lastDetection = { text, format };
  return format;
}

function detect(text: string): TextFormat {
  const body = text.trim();
  if (!body) return { kind: 'plain' };
  if (LATEX_DOCUMENT.test(body) || (body.match(LATEX_COMMAND)?.length ?? 0) >= 2) return { kind: 'latex' };

  const outsideFences = body.replace(MD_FENCE, ' ');
  const tags = outsideFences.match(TAG)?.length ?? 0;
  if (tags >= 2) {
    // Markup inside code (JSX, PHP templates) is code; a page with a script in it is markup.
    const withoutMarkup = outsideFences.replace(CODE_BLOCKS, ' ').replace(TAG, '\n');
    const language = codeLanguage(outsideFences.replace(CODE_BLOCKS, ' '));
    if (language === 'php' || (hasCode(withoutMarkup) && language !== null && language !== 'css')) {
      return { kind: 'code', language };
    }
    return { kind: 'html', xml: /^<\?xml\b/.test(body) };
  }
  if (/^[{[]/.test(body) && codeLanguage(body) === 'json') return { kind: 'code', language: 'json' };
  if (isYaml(outsideFences)) return { kind: 'code', language: 'yaml' };
  if (hasCode(outsideFences)) return { kind: 'code', language: codeLanguage(outsideFences) };
  return MARKDOWN.test(body) ? { kind: 'markdown' } : { kind: 'plain' };
}

/** The format as a request names it. Prose names none: its prompt stays as it was. */
export function requestFormat(format: TextFormat): { format?: RequestFormat; codeLanguage?: CodeLanguage } {
  switch (format.kind) {
    case 'plain':
      return {};
    case 'html':
      return { format: format.xml ? 'xml' : 'html' };
    case 'code':
      return format.language ? { format: 'code', codeLanguage: format.language } : { format: 'code' };
    default:
      return { format: format.kind };
  }
}
