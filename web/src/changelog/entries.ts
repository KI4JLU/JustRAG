import { compareVersionsDesc, parseNote, type ChangelogEntry } from './parseNote';

export type { ChangelogEntry };

/**
 * The notes files, one per release (`notes/vYY.M.N.md`), bundled with the
 * build: they are written and reviewed in the release PR (see
 * notes/README.md), so every environment shows the same text from the first
 * second. A file that does not parse is left out here and fails
 * entries.test.ts, so it never reaches a release.
 * Only lazily loaded views may import this module; the rest of the app takes
 * the headlines from heads.ts.
 */
const NOTE_FILES = import.meta.glob<string>('./notes/v*.md', {
  query: '?raw',
  import: 'default',
  eager: true,
});

function loadEntries(files: Record<string, string>): ChangelogEntry[] {
  const entries: ChangelogEntry[] = [];
  for (const [path, source] of Object.entries(files)) {
    const version = path.replace(/^.*\/(.+)\.md$/, '$1');
    try {
      entries.push(parseNote(version, source));
    } catch (err) {
      console.warn(`changelog: skipping ${path}:`, err);
    }
  }
  return entries.sort((a, b) => compareVersionsDesc(a.version, b.version));
}

/** Every release with notes, newest first. */
export const CHANGELOG_ENTRIES: readonly ChangelogEntry[] = loadEntries(NOTE_FILES);

/** The raw notes files by path, for entries.test.ts. */
export const CHANGELOG_NOTE_FILES: Readonly<Record<string, string>> = NOTE_FILES;

/** The page anchor of a release: `v26.12.1` → `v26-12-1`. */
export function changelogAnchor(version: string): string {
  return version.replace(/\./g, '-');
}
