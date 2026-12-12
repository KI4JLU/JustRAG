import { describe, expect, it } from 'vitest';
import { blankSourceMetadata, parseSourceMetadata } from './sourceMetadata';

// Oracle: the shape go-backend/internal/gitrepo/frontmatter.go writes —
// an optional "# title", then "- Label: value" lines, then a blank line.
const ARTICLE = '- Kategorie: Einstieg & Knowledge Bases\n- Stichwörter: Startseite, Einstiegsfragen, RAG\n\n## Startseite eines Themas\n\nText.';

describe('parseSourceMetadata', () => {
  it('reads the fields and splits the keywords', () => {
    const meta = parseSourceMetadata(ARTICLE)!;
    expect(meta.fields).toEqual([{ label: 'Kategorie', value: 'Einstieg & Knowledge Bases' }]);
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
