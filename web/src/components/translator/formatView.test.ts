import { describe, expect, it } from 'vitest';
import { markSentences } from './formatSentences';
import { applyRunEdits, renderFormatted } from './formatView';
import { codeLanguage, detectFormat, formatName } from './textFormat';

const edit = (raw: string, format: Parameters<typeof renderFormatted>[1], index: number, text: string): string => {
  const { runs } = renderFormatted(raw, format);
  return applyRunEdits(raw, runs, new Map([[index, text]]));
};

describe('detectFormat', () => {
  it('keeps prose that starts a line with a keyword prose', () => {
    expect(detectFormat('Hello friend\nif you could help me.').kind).toBe('plain');
  });

  it('keeps prose with optional endings, brackets or semicolons prose', () => {
    expect(detectFormat('Alle Mitarbeiter(innen) sind herzlich zur Feier eingeladen.').kind).toBe('plain');
    expect(detectFormat('Sehr geehrte(r) Frau/Herr Muster, vielen Dank für Ihre Nachricht.').kind).toBe('plain');
    expect(detectFormat('Einzureichen sind:\n- ein Lebenslauf;\n- ein Anschreiben;\n- Zeugnisse.').kind).toBe('markdown');
  });

  it('reads a text of many blank lines in linear time', () => {
    const text = `word${'\n'.repeat(30000)}end`;
    const start = performance.now();
    detectFormat(text);
    // Line rules that crossed blank lines took most of a second here.
    expect(performance.now() - start).toBeLessThan(100);
  });

  it.each([
    ['Hallo Welt, wie geht es dir?', 'plain'],
    ['## Titel\n\n- eins\n- zwei', 'markdown'],
    ['Das ist **wichtig** und [ein Link](https://x.de).', 'markdown'],
    ['<h2>Titel</h2>\n<p>Ein Absatz.</p>', 'html'],
    ['<?xml version="1.0"?>\n<note><to>Anna</to><body>Hallo</body></note>', 'html'],
    ['\\documentclass{article}\n\\begin{document}\nHallo.\n\\end{document}', 'latex'],
    ['\\section{Einleitung}\nDas ist \\textbf{wichtig}.', 'latex'],
    ['def greet(name):\n    """Sagt Hallo."""\n    print(f"Hallo {name}")\n', 'code'],
    ['const x = 1;\nconsole.log("Hallo Welt");\n', 'code'],
    ['{"title": "Hallo Welt", "count": 2}', 'code'],
  ])('%j is %s', (text, kind) => {
    expect(detectFormat(text).kind).toBe(kind);
  });

  it('names the programming language', () => {
    expect(formatName(detectFormat('def greet(name):\n    print(f"Hallo {name}")\n'))).toBe('Python');
    expect(formatName(detectFormat('package main\n\nfunc main() {\n\tfmt.Println("Hallo")\n}\n'))).toBe('Go');
    expect(formatName(detectFormat('<h2>Titel</h2><p>Absatz</p>'))).toBe('HTML');
    expect(formatName(detectFormat('Hallo'))).toBeNull();
  });

  it('reads JSX as code, not as a page', () => {
    const jsx = 'export function Hallo() {\n  const name = useName();\n  return <div className="x"><h1>Willkommen zurück</h1></div>;\n}\n';
    expect(detectFormat(jsx)).toEqual({ kind: 'code', language: 'javascript' });
  });

  it('keeps a few lines of „key: value" prose as prose', () => {
    expect(detectFormat('Datum: Montag\nOrt: Raum 12\nThema: Haushalt').kind).not.toBe('code');
    expect(codeLanguage('Ein ganz normaler Satz.')).toBeNull();
  });
});

describe('HTML', () => {
  const page = '<p>\u00a0</p>\n<h2 class="hidden">Was ist&nbsp;IAM?</h2>\n<p>Es verwaltet <strong>Konten</strong> &amp; Rechte.</p>\n<script>alert(1)</script>';

  it('renders sanitised, the text between tags as runs', () => {
    const { html, runs } = renderFormatted(page, { kind: 'html', xml: false });
    expect(runs.map((run) => run.text)).toEqual(['Was ist\u00a0IAM?', 'Es verwaltet', 'Konten', '& Rechte.']);
    expect(html).toContain('<h2><span data-run="0">');
    expect(html).not.toContain('script');
    // The page's classes would meet the app's utilities.
    expect(html).not.toContain('hidden');
    // A spacer paragraph collapses as it does in the translation, where the model writes a plain space.
    expect(html).toContain('<p> </p>');
  });

  it('loads no image: each becomes a placeholder named by its description or file name', () => {
    const { html } = renderFormatted('<p><img src="/media/iam%20hub.png?x=1"> <img src="https://x.test/a.png" alt="Schema"></p>', { kind: 'html', xml: false });
    expect(html).not.toContain('<img');
    expect(html).toContain('<span data-image="iam hub.png" title="/media/iam%20hub.png?x=1"></span>');
    expect(html).toContain('data-image="Schema"');
    expect(renderFormatted('<p><img src="../resolveuid/1a/@@images/image/page"></p>', { kind: 'html', xml: false }).html).toContain('data-image=""');
  });

  it('changes only the edited text, escaped, and keeps the rest byte for byte', () => {
    expect(edit(page, { kind: 'html', xml: false }, 3, '<und> Rechte.')).toBe(page.replace('&amp; Rechte.', '&lt;und&gt; Rechte.'));
    expect(edit(page, { kind: 'html', xml: false }, 0, 'What is\u00a0IAM?')).toBe(page.replace('Was ist&nbsp;IAM?', 'What is&nbsp;IAM?'));
    expect(edit(page, { kind: 'html', xml: false }, 1, 'Es verwaltet')).toBe(page);
  });
});

describe('LaTeX', () => {
  const doc = [
    '\\documentclass{article}',
    '\\title{Über \\LaTeX}',
    '\\begin{document}',
    '\\maketitle',
    '\\section{Einleitung}',
    'Das ist \\textbf{wichtig}, sagt M\\"uller -- zu 50\\%.% ein Kommentar',
    '',
    '\\begin{itemize}',
    '  \\item Erstens',
    '  \\item Zweitens$^2$',
    '\\end{itemize}',
    '\\unbekannt{Text}\\footnote{Eine Fußnote.}',
    '\\end{document}',
  ].join('\n');

  it('renders a readable document', () => {
    const { html, runs } = renderFormatted(doc, { kind: 'latex' });
    expect(html).toContain('<h1>');
    expect(html).toMatch(/<h2><span data-run="\d+">Einleitung<\/span><\/h2>/);
    expect(html).toContain('<strong>');
    expect(html).toMatch(/<ul>\s*<li>/);
    expect(html).toContain('\\unbekannt');
    expect(html).not.toContain('Kommentar');
    expect(runs.map((run) => run.text)).toEqual(
      expect.arrayContaining(['Einleitung', 'Das ist', 'wichtig', ', sagt Müller – zu 50%.', 'Erstens', 'Zweitens', 'Text', 'Eine Fußnote.']),
    );
  });

  it('shows an included graphic as a placeholder named by its file', () => {
    const { html } = renderFormatted('\\begin{document}\n\\section{A}\n\\includegraphics[width=5cm]{bilder/hub.pdf}\n\\end{document}', { kind: 'latex' });
    expect(html).toContain('<span data-image="hub.pdf" title="bilder/hub.pdf"></span>');
  });

  it('writes an edit back escaped, commands untouched', () => {
    const { runs } = renderFormatted(doc, { kind: 'latex' });
    const index = runs.findIndex((run) => run.text === ', sagt Müller – zu 50%.');
    const out = applyRunEdits(doc, runs, new Map([[index, ', says Müller – at 50% & more.']]));
    expect(out).toContain('\\textbf{wichtig}, says Müller – at 50\\% \\& more.% ein Kommentar');
    expect(out.replace(', says Müller – at 50\\% \\& more.', ', sagt M\\"uller -- zu 50\\%.')).toBe(doc);
  });
});

describe('code', () => {
  const python = 'def greet(name):\n    """Sagt jedem freundlich Hallo."""\n    # Grüßt die Person\n    print(f"Hallo lieber Mensch {name}")\n    return "ok"\n';

  it('colours the code; comments and prose strings are runs, other strings are not', () => {
    const { html, runs } = renderFormatted(python, { kind: 'code', language: 'python' });
    expect(runs.map((run) => run.text)).toEqual(['Sagt jedem freundlich Hallo.', 'Grüßt die Person', 'Hallo lieber Mensch {name}']);
    expect(html).toContain('<span class="text-primary">def</span>');
    expect(html).toContain('<pre');
  });

  it('keeps an edited string a string and a line comment on its line', () => {
    expect(edit(python, { kind: 'code', language: 'python' }, 2, 'Hello "dear" human {name}')).toContain('print(f"Hello \\"dear\\" human {name}")');
    expect(edit(python, { kind: 'code', language: 'python' }, 1, 'Greets\nthe person')).toContain('# Greets the person\n');
  });
});

describe('sentences in the formatted view', () => {
  it('marks each sentence, split inside a run, with its source and its words', () => {
    const raw = '<p>Erster Satz. Zweiter <b>fetter</b> Satz.</p>';
    const { html, runs } = renderFormatted(raw, { kind: 'html', xml: false });
    const root = document.createElement('div');
    root.innerHTML = html;
    markSentences(root, raw, runs, {
      sentences: ['<p>Erster Satz. ', 'Zweiter <b>fetter</b> Satz.</p>'],
      className: 'sentence-item',
      mapping: [1, 0],
      words: true,
    });
    const marked = [...root.querySelectorAll<HTMLElement>('.sentence-item')].map((element) => [element.dataset.index, element.dataset.sourceIndex, element.textContent]);
    expect(marked).toEqual([['0', '1', 'Erster Satz. '], ['1', '0', 'Zweiter'], ['1', '0', 'fetter'], ['1', '0', 'Satz.']]);
    // Token indices count the tags of the raw sentence: `Zweiter`, ` `, `<b>`, `fetter`.
    expect(root.querySelector<HTMLElement>('[data-index="1"] .word-item')?.dataset.tokenIndex).toBe('0');
    expect([...root.querySelectorAll<HTMLElement>('.word-item')].find((word) => word.textContent === 'fetter')?.dataset.tokenIndex).toBe('3');
  });

  it('ties a word of a string to the string, not to the identifier of the same name', () => {
    const raw = 'const title = "title goes here";';
    const { html, runs } = renderFormatted(raw, { kind: 'code', language: 'javascript' });
    const root = document.createElement('div');
    root.innerHTML = html;
    markSentences(root, raw, runs, { sentences: [raw], className: 'sentence-item', words: true });
    const word = [...root.querySelectorAll<HTMLElement>('.word-item')].find((element) => element.textContent === 'title');
    // Tokens: const, ' ', title, ' ', =, ' ', ", title — the string's word is the eighth.
    expect(word?.dataset.tokenIndex).toBe('7');
  });

  it('ignores run marks and resource attributes a pasted page brings along', () => {
    const raw = '<p>First</p><p data-run="0">Second</p><svg><image href="/x.png"></image></svg><table background="/y.png"><tr><td>Third</td></tr></table>';
    const { html, runs } = renderFormatted(raw, { kind: 'html', xml: false });
    expect(html).not.toMatch(/href|background|<svg|<image/);
    expect(runs.map((run) => run.text)).toEqual(['First', 'Second', 'Third']);
    const root = document.createElement('div');
    root.innerHTML = html;
    expect([...root.querySelectorAll<HTMLElement>('[data-run]')].map((span) => [span.dataset.run, span.textContent])).toEqual([
      ['0', 'First'], ['1', 'Second'], ['2', 'Third'],
    ]);
    expect(applyRunEdits(raw, runs, new Map([[2, 'Dritte']]))).toBe(raw.replace('Third', 'Dritte'));
  });

  it('writes edits back in raw order, whatever order the runs are shown in', () => {
    const raw = '\\author{Ann}\\title{Paper}\\begin{document}\\maketitle\\end{document}';
    const { runs } = renderFormatted(raw, { kind: 'latex' });
    const edits = new Map(runs.map((run, index) => [index, run.text === 'Ann' ? 'Bea' : 'Studie']));
    expect(applyRunEdits(raw, runs, edits)).toBe('\\author{Bea}\\title{Studie}\\begin{document}\\maketitle\\end{document}');
  });

  it('shows a title that makes the title once, and a document it cannot read as it is', () => {
    const raw = '\\title{A \\maketitle}\\begin{document}\\maketitle\\end{document}';
    expect(() => renderFormatted(raw, { kind: 'latex' })).not.toThrow();
  });

  it('keeps the interpolations of a template string, and SQL strings as they are', () => {
    const js = 'console.log(`Hello there ${name}, welcome back!`);';
    const { runs } = renderFormatted(js, { kind: 'code', language: 'javascript' });
    expect(runs.map((run) => run.text)).toEqual(['Hello there ', ', welcome back!']);
    expect(applyRunEdits(js, runs, new Map([[0, 'Hallo du ']]))).toBe('console.log(`Hallo du ${name}, welcome back!`);');
    const sql = "SELECT 'it''s a long sentence for people' FROM t; -- a comment for people";
    expect(renderFormatted(sql, { kind: 'code', language: 'sql' }).runs.map((run) => run.text)).toEqual(['a comment for people']);
  });

  it.each(['shell', 'yaml'] as const)('keeps single-quoted strings of %s as they are, double-quoted ones editable', (language) => {
    const raw = language === 'shell'
      ? `echo 'Das ist ein guter Text \\'\necho "Noch ein guter Text"`
      : `a: 'Das ist ein guter Text \\'\nb: "Noch ein guter Text"`;
    expect(renderFormatted(raw, { kind: 'code', language }).runs.map((run) => run.text)).toEqual(['Noch ein guter Text']);
  });

  it('escapes quotes and trailing backslashes in an edited string, and leaves a template with code in it alone', () => {
    const js = 'say("Hello there, my good friend");';
    expect(edit(js, { kind: 'code', language: 'javascript' }, 0, 'He said ""yes"" \\')).toBe('say("He said \\"\\"yes\\"\\" \\\\");');
    const template = 'log(`Hello there ${value.replace("}", "")} and more of it`);';
    expect(renderFormatted(template, { kind: 'code', language: 'javascript' }).runs).toEqual([]);
  });

  it('ties no word to a token where the shown text is decoded', () => {
    const raw = '<p>caf&eacute; café</p>';
    const { html, runs } = renderFormatted(raw, { kind: 'html', xml: false });
    const root = document.createElement('div');
    root.innerHTML = html;
    markSentences(root, raw, runs, { sentences: [raw], className: 'sentence-item', words: true });
    // Neither may point at the other's token: the run's place in the raw text is not the shown one.
    expect([...root.querySelectorAll<HTMLElement>('.word-item')].map((word) => word.dataset.tokenIndex)).toEqual([undefined, undefined]);
  });

  it('leaves a template with a template inside alone, and ends an edited docstring safely', () => {
    const nested = 'console.log(`Hello there ${`first name`.trim()} and more of it`);';
    expect(renderFormatted(nested, { kind: 'code', language: 'javascript' }).runs).toEqual([]);
    const python = 'def greet():\n    """Greets the person who is reading this."""\n';
    expect(edit(python, { kind: 'code', language: 'python' }, 0, 'Say "hello"')).toContain('"""Say "hello\\""""');
  });
});
