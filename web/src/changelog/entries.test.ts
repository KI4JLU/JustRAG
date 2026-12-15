import { describe, expect, it } from 'vitest';
import { CHANGELOG_ENTRIES, CHANGELOG_NOTE_FILES, changelogAnchor } from './entries';
import { CHANGELOG_HEADS, changelogHead } from './heads';
import { compareVersionsDesc, parseNote } from './parseNote';

const VALID = `---
date: 2026-12-11
title.de: Titel
title.en: Title
---

<!-- de -->

Text **fett**.

- Punkt

<!-- en -->

Text **bold**.
`;

describe('release notes files', () => {
  it.each(Object.entries(CHANGELOG_NOTE_FILES))('%s parses', (path, source) => {
    const version = path.replace(/^.*\/(.+)\.md$/, '$1');
    expect(() => parseNote(version, source)).not.toThrow();
  });

  it('are loaded newest first', () => {
    expect(CHANGELOG_ENTRIES.length).toBe(Object.keys(CHANGELOG_NOTE_FILES).length);
    const versions = CHANGELOG_ENTRIES.map((e) => e.version);
    expect(versions).toEqual([...versions].sort(compareVersionsDesc));
  });
});

describe('parseNote', () => {
  it('reads date, titles and both bodies', () => {
    expect(parseNote('v26.12.1', VALID)).toEqual({
      version: 'v26.12.1',
      date: '2026-12-11',
      title: { de: 'Titel', en: 'Title' },
      body: { de: 'Text **fett**.\n\n- Punkt', en: 'Text **bold**.' },
    });
  });

  it('keeps a colon inside a title', () => {
    const src = VALID.replace('title.en: Title', 'title.en: New: the library');
    expect(parseNote('v26.12.1', src).title.en).toBe('New: the library');
  });

  it.each([
    ['a file name that is not a version', 'notes', VALID, /release version/],
    ['no front matter', 'v26.12.1', VALID.replace(/^---[\s\S]*?---\n/, ''), /front matter/],
    ['a bad date', 'v26.12.1', VALID.replace('2026-12-11', '11.12.2026'), /date/],
    ['a day the calendar lacks', 'v26.12.1', VALID.replace('2026-12-11', '2026-02-31'), /calendar day/],
    ['a missing title', 'v26.12.1', VALID.replace('title.en: Title\n', ''), /title\.en/],
    ['a missing language', 'v26.12.1', VALID.replace(/<!-- en -->[\s\S]*$/, ''), /<!-- en -->/],
    ['a language twice', 'v26.12.1', `${VALID}\n<!-- de -->\nNoch mal.\n`, /twice/],
  ])('rejects %s', (_, version, source, reason) => {
    expect(() => parseNote(version, source)).toThrow(reason);
  });
});

describe('compareVersionsDesc', () => {
  it('orders numerically, not as text', () => {
    expect(['v26.9.3', 'v26.12.0', 'v26.12.10', 'v26.12.2'].sort(compareVersionsDesc)).toEqual([
      'v26.12.10',
      'v26.12.2',
      'v26.12.0',
      'v26.9.3',
    ]);
  });
});

describe('changelogHead / changelogAnchor', () => {
  it('the heads name the same releases as the full notes, without their text', () => {
    expect(CHANGELOG_HEADS).toEqual(CHANGELOG_ENTRIES.map(({ version, date, title }) => ({ version, date, title })));
  });

  it('finds a release and builds its anchor', () => {
    const first = CHANGELOG_HEADS[0];
    expect(changelogHead(first.version)).toBe(first);
    expect(changelogHead('v1.0.0')).toBeUndefined();
    expect(changelogHead(undefined)).toBeUndefined();
    expect(changelogAnchor('v26.12.1')).toBe('v26-12-1');
  });
});
