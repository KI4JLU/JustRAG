import { describe, expect, it } from 'vitest';
import JSZip from 'jszip';
import { documentDocx, documentPdf, markdownPlainText, parseInlineMarkdown, stripInlineMarkdown } from './exportDocuments';

const readBlob = (blob: Blob): Promise<ArrayBuffer> =>
  new Promise((resolve) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as ArrayBuffer);
    reader.readAsArrayBuffer(blob);
  });

// ORACLES: the strings and the file markers written out by hand (a Word file is a zip with
// `word/document.xml`, a PDF starts with `%PDF`).
describe('parseInlineMarkdown', () => {
  it('splits bold, italic, underline and code and keeps the rest', () => {
    expect(parseInlineMarkdown('a **b** *c* __d__ `e` f')).toEqual([
      { text: 'a ' },
      { text: 'b', bold: true },
      { text: ' ' },
      { text: 'c', italic: true },
      { text: ' ' },
      { text: 'd', underline: true },
      { text: ' ' },
      { text: 'e', code: true },
      { text: ' f' },
    ]);
    expect(parseInlineMarkdown('')).toEqual([]);
  });
});

describe('stripInlineMarkdown', () => {
  it('drops the signs', () => {
    expect(stripInlineMarkdown('**a** *b* __c__ `d`')).toBe('a b c d');
  });
});

describe('markdownPlainText', () => {
  it('reads a summary as plain text: no signs, paragraphs apart, other blocks on their own lines', () => {
    const markdown = [
      '# Zusammenfassung',
      '',
      'Es ging um **Evaluation**',
      'und das Budget.',
      '',
      '- Punkt eins',
      '- Punkt zwei',
      '',
      '---',
      '',
      '| Name | Frist |',
      '|---|---|',
      '| Anna | Montag |',
    ].join('\n');
    expect(markdownPlainText(markdown)).toBe(
      // A paragraph has a blank line before and after it; the other blocks follow each other directly.
      'Zusammenfassung\n\nEs ging um Evaluation und das Budget.\n\nPunkt eins\nPunkt zwei\nName\tFrist\nAnna\tMontag',
    );
  });
});

describe('documentDocx', () => {
  it('makes a Word file with the title and the lines of the record', async () => {
    const blob = await documentDocx('[00:00:00] Anna:\nGuten Morgen.', 'Sitzung', false);
    const zip = await JSZip.loadAsync(await readBlob(blob));
    const xml = await zip.file('word/document.xml')!.async('string');
    expect(xml).toContain('Sitzung');
    expect(xml).toContain('Guten Morgen.');
    expect(blob.type).toBe('application/vnd.openxmlformats-officedocument.wordprocessingml.document');
  });

  it('writes a Markdown summary with its headings and bullets', async () => {
    const blob = await documentDocx('# Titel\n\n- Eins', 'ignoriert', true);
    const zip = await JSZip.loadAsync(await readBlob(blob));
    const xml = await zip.file('word/document.xml')!.async('string');
    expect(xml).toContain('Titel');
    expect(xml).toContain('• ');
    // A Markdown text brings its own title.
    expect(xml).not.toContain('ignoriert');
  });
});

describe('documentPdf', () => {
  it('makes a PDF', async () => {
    const blob = await documentPdf('[00:00:00] Anna:\nGuten Morgen.', 'Sitzung', false);
    const bytes = new Uint8Array(await readBlob(blob));
    expect(String.fromCharCode(...bytes.slice(0, 5))).toBe('%PDF-');
    expect(blob.type).toBe('application/pdf');
  });
});
