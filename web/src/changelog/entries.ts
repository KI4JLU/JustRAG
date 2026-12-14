import type { Language } from '../i18n/translations';
import { compareVersionsDesc, parseNote } from './parseNote';

/**
 * One release on the changelog page („Neuigkeiten"): what the release brought
 * to users, in plain language — not the commit list of CHANGELOG.md.
 */
export interface ChangelogEntry {
  /** The release tag, `vYY.M.N`. */
  version: string;
  /** Release day, `YYYY-MM-DD`. */
  date: string;
  /** One line: what is new. Also the release notification's body. */
  title: Record<Language, string>;
  /** Markdown. */
  body: Record<Language, string>;
}

/**
 * The notes files, one per release (`notes/vYY.M.N.md`), bundled with the
 * build: they are written and reviewed in the release PR (see
 * notes/README.md), so every environment shows the same text from the first
 * second. A file that does not parse is left out here and fails
 * entries.test.ts, so it never reaches a release.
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

/** The entry of a release, or undefined when it has no notes. */
export function changelogEntry(version: string | undefined): ChangelogEntry | undefined {
  return version ? CHANGELOG_ENTRIES.find((e) => e.version === version) : undefined;
}
