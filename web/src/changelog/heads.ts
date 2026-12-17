import { compareVersionsDesc, parseNoteHead, type ChangelogHead } from './parseNote';

/**
 * Version, date and headline of every release with notes — all the
 * notifications need. The texts are in entries.ts, which only the changelog
 * page and the release notes dialog load: they grow with every release and
 * must not weigh on the app's start.
 */
const HEAD_FILES = import.meta.glob<string>('./notes/v*.md', {
  query: '?head', // the front matter alone, see web/changelogHeads.ts
  import: 'default',
  eager: true,
});

function loadHeads(files: Record<string, string>): ChangelogHead[] {
  const heads: ChangelogHead[] = [];
  for (const [path, source] of Object.entries(files)) {
    try {
      heads.push(parseNoteHead(path.replace(/^.*\/(.+)\.md$/, '$1'), source));
    } catch (err) {
      console.warn(`changelog: skipping ${path}:`, err);
    }
  }
  return heads.sort((a, b) => compareVersionsDesc(a.version, b.version));
}

/** Every release with notes, newest first. */
export const CHANGELOG_HEADS: readonly ChangelogHead[] = loadHeads(HEAD_FILES);

/** The head of a release, or undefined when it has no notes. */
export function changelogHead(version: string | undefined): ChangelogHead | undefined {
  return version ? CHANGELOG_HEADS.find((e) => e.version === version) : undefined;
}
