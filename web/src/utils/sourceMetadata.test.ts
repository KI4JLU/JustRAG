import { describe, expect, it } from 'vitest';
import { blankSourceMetadata, parseSourceMetadata } from './sourceMetadata';

// Oracle: the shape go-backend/internal/gitrepo/frontmatter.go writes —
// an optional "# title", then "- Label: value" lines, then a blank line.
const ARTICLE = '- Kategorie: Einstieg & Knowledge Bases\n- Stichwörter: Startseite, Einstiegsfragen, RAG\n\n## Startseite eines Themas\n\nText.';

describe('parseSourceMetadata', () => {
  it('reads the fields and splits the keywords', () => {
    const meta = parseSourceMetadata(ARTICLE)!;
    expect(meta.fields).toEqual([{ label: 'Kategorie', value: 'Einstieg & Knowledge Bases', chips: ['Einstieg & Knowledge Bases'] }]);
    expect(meta.keywords).toEqual(['Startseite', 'Einstiegsfragen', 'RAG']);
    expect(meta.keywordLabel).toBe('Stichwörter');
  });

  it('finds the list after a title heading', () => {
    const meta = parseSourceMetadata('# Anmelden\n\n- Schlagwörter: login, sso\n\nText.')!;
    expect(meta.keywords).toEqual(['login', 'sso']);
    expect(meta.keywordLabel).toBe('Schlagwörter');
  });

  it('leaves an ordinary leading bullet list alone', () => {
    expect(parseSourceMetadata('- Schritt eins: öffnen\n- Schritt zwei: speichern\n\nText.')).toBeNull();
    expect(parseSourceMetadata('Ein Absatz.\n\n- Kategorie: A\n')).toBeNull();
  });

  it('needs the list to end the block', () => {
    expect(parseSourceMetadata('- Kategorie: A\nweiter im Text')).toBeNull();
    expect(parseSourceMetadata('- Kategorie: A')).not.toBeNull();
  });

  it('blanks the list rune for rune, so offsets after it still hold', () => {
    const content = '- Kategorie: Über\n- Stichwörter: Ä, Ö\n\nDanach.';
    const meta = parseSourceMetadata(content)!;
    const blanked = blankSourceMetadata(content, meta);
    expect([...blanked].length).toBe([...content].length);
    expect(blanked.trim()).toBe('Danach.');
    expect([...blanked].indexOf('D')).toBe([...content].indexOf('D'));
  });
});

describe('parseSourceMetadata, stricter cases', () => {
  it('ignores a list under a lower heading', () => {
    expect(parseSourceMetadata('## Literatur\n\n- Quelle: [Handbuch](guide.md)\n')).toBeNull();
  });

  it('does not take inherited keys for labels', () => {
    expect(parseSourceMetadata('- __proto__: x\n- constructor: y\n')).toBeNull();
    const meta = parseSourceMetadata('- Kategorie: A\n- __proto__: x\n')!;
    expect(meta.fields.map(f => f.label)).toEqual(['Kategorie', '__proto__']);
  });
});

describe('parseSourceMetadata categories', () => {
  it('keeps one category whole and splits a list of categories', () => {
    const one = parseSourceMetadata('- Kategorie: Dateien, Ordner & Uploads\n')!;
    expect(one.fields[0].chips).toEqual(['Dateien, Ordner & Uploads']);
    const list = parseSourceMetadata('- Kategorien: A, B, A\n- Beschreibung: x, y\n')!;
    expect(list.fields[0].chips).toEqual(['A', 'B']);
    expect(list.fields[1].chips).toBeUndefined();
  });
});
