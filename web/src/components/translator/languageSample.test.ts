import { describe, expect, it } from 'vitest';
import { languageSample, proseWeight } from './languageSample';

// Oracle: the translator's language rules — detection reads the prose inside code and markup, not the keywords, tag
// names and identifiers, and does so for every language the translator offers, scripts without
// spaces included. The expected samples are written out by hand.
describe('languageSample', () => {
  it('reads prose with an inline function call, and prose that starts a line with a keyword', () => {
    expect(languageSample('Die Funktion `getUser()` liefert den aktuellen Benutzer.', 500)).toContain('liefert den aktuellen Benutzer');
    expect(languageSample('Hello friend\nif you could help me.', 500)).toContain('help me');
  });

  it('samples plain prose from its start, as it is', () => {
    expect(languageSample('  Das ist ein ganz normaler Text.  ', 500)).toBe('Das ist ein ganz normaler Text.');
    expect(languageSample('Ein Satz. Noch einer, der zu lang ist.', 12)).toBe('Ein Satz.');
  });

  it('samples prose with optional endings and lists that end in semicolons', () => {
    expect(languageSample('Alle Mitarbeiter(innen) sind eingeladen.', 500)).toBe('Alle Mitarbeiter(innen) sind eingeladen.');
    expect(languageSample('<p>Hallo.</p><p>Alle Mitarbeiter(innen) sind eingeladen.</p>', 500)).toContain('sind eingeladen');
    expect(languageSample('Nötig sind:\n- ein Lebenslauf;\n- ein Anschreiben.', 500)).toContain('ein Lebenslauf');
  });

  it('reads the German copy of an HTML page, not its markup', () => {
    const html = `<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><title>Startseite der Bibliothek</title>
<style>body { font-family: sans-serif; }</style>
<script>const greeting = document.querySelector('#hello'); window.addEventListener('load', init);</script>
</head><body><div class="container"><header class="site-header"><nav><ul><li><a href="/">Home</a></li></ul></nav></header>
<main><h1>Willkommen in der Universit&auml;tsbibliothek</h1>
<p>Hier finden Sie B&uuml;cher, Zeitschriften und Datenbanken f&uuml;r Ihr Studium.</p>
<img src="logo.png" alt="Logo der Universität Gießen"></main></div></body></html>`;
    const sample = languageSample(html, 500);
    expect(sample).toContain('Willkommen in der Universitätsbibliothek');
    expect(sample).toContain('Hier finden Sie Bücher, Zeitschriften und Datenbanken für Ihr Studium.');
    expect(sample).toContain('Logo der Universität Gießen');
    expect(sample).not.toMatch(/container|querySelector|font-family|DOCTYPE/);
  });

  it('reads the strings and comments of program code, not its keywords', () => {
    const code = `import { useState } from 'react';
// Zeigt die Begrüßung für angemeldete Nutzende an
export function Greeting({ name }: { name: string }) {
  const [open, setOpen] = useState(false);
  return <p className="greeting">Hallo {name}, schön dass Sie wieder da sind.</p>;
}
const error = "Die Datei konnte nicht gespeichert werden.";`;
    const sample = languageSample(code, 500);
    expect(sample).toContain('Zeigt die Begrüßung für angemeldete Nutzende an');
    expect(sample).toContain('Die Datei konnte nicht gespeichert werden.');
    expect(sample).toContain('schön dass Sie wieder da sind.');
    expect(sample).not.toMatch(/useState|export function|setOpen/);
  });

  it('reads Python docstrings and strings', () => {
    const code = `def speichern(pfad):
    """Speichert die Tabelle unter dem angegebenen Pfad."""
    if not pfad:
        raise ValueError("Bitte geben Sie einen gültigen Pfad an.")
    return True`;
    const sample = languageSample(code, 500);
    expect(sample).toContain('Speichert die Tabelle unter dem angegebenen Pfad.');
    expect(sample).toContain('Bitte geben Sie einen gültigen Pfad an.');
    expect(sample).not.toContain('raise');
  });

  it('works for every script: French, Ukrainian, Chinese and Japanese copy in markup', () => {
    const cases: Array<[string, string]> = [
      ['<div class="card"><p>Bienvenue à la bibliothèque universitaire.</p></div>', 'Bienvenue à la bibliothèque universitaire.'],
      ['<div class="card"><p>Ласкаво просимо до бібліотеки.</p></div>', 'Ласкаво просимо до бібліотеки.'],
      ['<div class="card"><p>欢迎来到大学图书馆。</p></div>', '欢迎来到大学图书馆。'],
      ['<div class="card"><span>大学図書館へようこそ。</span></div>', '大学図書館へようこそ。'],
    ];
    for (const [html, prose] of cases) expect(languageSample(html, 500)).toBe(prose);
  });

  it('reads markup the formatted field escaped as typed', () => {
    const escaped =
      '&lt;div class="container"&gt;&lt;header class="site-header"&gt;&lt;nav&gt;&lt;a href="/"&gt;Home&lt;/a&gt;&lt;/nav&gt;&lt;/header&gt;' +
      '&lt;h1&gt;Willkommen in der Universitätsbibliothek&lt;/h1&gt;';
    expect(languageSample(escaped, 500)).toBe('Willkommen in der Universitätsbibliothek');
    expect(languageSample('\\<p class="intro"\\>Hallo zusammen, schön euch zu sehen.\\</p\\>\\<p\\>Bis bald.\\</p\\>', 500)).toBe(
      'Hallo zusammen, schön euch zu sehen.\nBis bald.',
    );
  });

  it('tells a German page with an English heading by its body text', () => {
    const html =
      '<header><h1>University Library Portal</h1><nav><a href="/">Home</a><a href="/help">Help and Support</a></nav></header>' +
      '<main><p>Hier finden Sie Bücher, Zeitschriften und Datenbanken für Ihr Studium.</p>' +
      '<p>Die Ausleihe ist mit dem Studierendenausweis kostenlos möglich.</p></main>';
    const sample = languageSample(html, 200);
    expect(sample.startsWith('Hier finden Sie Bücher, Zeitschriften und Datenbanken für Ihr Studium.')).toBe(true);
    expect(sample.indexOf('University Library Portal')).toBeGreaterThan(sample.indexOf('Die Ausleihe'));
  });

  it('tells German code by its strings, not an English comment at the top', () => {
    const code = `// Library portal: login form
export function LoginForm() {
  return <p>{t("Bitte melden Sie sich mit Ihrer Hochschulkennung an, um fortzufahren.")}</p>;
}`;
    expect(languageSample(code, 200).startsWith('Bitte melden Sie sich mit Ihrer Hochschulkennung an')).toBe(true);
  });

  it('ignores markdown code and keeps the prose around it', () => {
    const md = 'Installieren Sie das Paket mit dem folgenden Befehl:\n\n```bash\nnpm install --save my-package\n```\n';
    expect(languageSample(md, 500)).toBe('Installieren Sie das Paket mit dem folgenden Befehl:');
  });

  it('gives nothing for code or markup that holds no prose yet, rather than its English keywords', () => {
    expect(languageSample('const a = b + c;\nfunction f(x) { return x * 2; }', 500)).toBe('');
    // Half a page typed so far: only markup and a one-word link.
    expect(languageSample('<div class="container"><header class="site-header"><nav><a href="/">Home</a>', 50)).toBe('');
  });
});

describe('proseWeight', () => {
  it('counts runs of words, not identifiers or single words', () => {
    expect(proseWeight('Hallo Welt')).toBe(9);
    expect(proseWeight('Speichern')).toBe(0);
    expect(proseWeight('userName = getUser().name')).toBe(0);
    expect(proseWeight('snake_case dotted.name camelCase')).toBe(0);
    expect(proseWeight('図書館へようこそ')).toBeGreaterThan(0);
  });
});

describe('LaTeX', () => {
  it('reads the document text, not its commands', () => {
    const tex = '\\documentclass{article}\n\\usepackage{graphicx}\n\\begin{document}\n\\section{Introduction}\nDieser Bericht beschreibt die neue Verwaltung der Benutzerkonten an der Universität.\n\\end{document}';
    const sample = languageSample(tex, 200);
    expect(sample).toContain('Dieser Bericht beschreibt');
    expect(sample).not.toMatch(/documentclass|usepackage|graphicx/);
  });
});
