import type { Language } from '../i18n/translations';

/** What a release is called: enough for its notification. */
export interface ChangelogHead {
  /** The release tag, `vYY.M.N`. */
  version: string;
  /** Release day, `YYYY-MM-DD`. */
  date: string;
  /** One line: what is new. Also the release notification's body. */
  title: Record<Language, string>;
}

/**
 * One release on the changelog page („Neuigkeiten"): what the release brought
 * to users, in plain language — not the commit list of CHANGELOG.md.
 */
export interface ChangelogEntry extends ChangelogHead {
  /** Markdown. */
  body: Record<Language, string>;
}

const LANGUAGES: readonly Language[] = ['de', 'en'];
const VERSION_RE = /^v\d{2}\.\d{1,2}\.\d+$/;
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const FRONT_MATTER_RE = /^---\r?\n([\s\S]*?)\r?\n---\r?\n([\s\S]*)$/;
const LANG_MARKER_RE = /^<!--\s*(de|en)\s*-->\s*$/gm;

/** Parses the front matter of a notes file; the text after it is not looked at. Throws like parseNote. */
export function parseNoteHead(version: string, source: string): ChangelogHead {
  if (!VERSION_RE.test(version)) throw new Error(`file name is not a release version (vYY.M.N): ${version}`);

  const fm = FRONT_MATTER_RE.exec(source);
  if (!fm) throw new Error('missing front matter (--- … ---)');
  const meta = new Map<string, string>();
  for (const line of fm[1].split(/\r?\n/)) {
    if (!line.trim()) continue;
    const colon = line.indexOf(':');
    if (colon < 1) throw new Error(`front matter line is not "key: value": ${line}`);
    meta.set(line.slice(0, colon).trim(), line.slice(colon + 1).trim());
  }

  const date = meta.get('date') ?? '';
  if (!DATE_RE.test(date)) throw new Error(`date is not YYYY-MM-DD: "${date}"`);
  // The shape alone lets 2026-02-31 through, which Date rolls over to March.
  const day = new Date(`${date}T00:00:00Z`);
  if (Number.isNaN(day.getTime()) || day.toISOString().slice(0, 10) !== date) {
    throw new Error(`date is not a calendar day: "${date}"`);
  }

  const title: Partial<Record<Language, string>> = {};
  for (const lang of LANGUAGES) {
    title[lang] = meta.get(`title.${lang}`) ?? '';
    if (!title[lang]) throw new Error(`missing title.${lang}`);
  }
  return { version, date, title: title as Record<Language, string> };
}

/**
 * Parses one release-notes file (`notes/vYY.M.N.md`, format in
 * notes/README.md) into an entry. Throws with the reason when the file
 * does not follow the format; the caller decides whether that is fatal.
 */
export function parseNote(version: string, source: string): ChangelogEntry {
  const head = parseNoteHead(version, source);
  const text = FRONT_MATTER_RE.exec(source)?.[2] ?? '';

  const body: Partial<Record<Language, string>> = {};
  const markers = [...text.matchAll(LANG_MARKER_RE)];
  markers.forEach((m, i) => {
    const lang = m[1] as Language;
    if (body[lang] !== undefined) throw new Error(`language section <!-- ${lang} --> appears twice`);
    const end = i + 1 < markers.length ? markers[i + 1].index : text.length;
    body[lang] = text.slice(m.index + m[0].length, end).trim();
  });

  for (const lang of LANGUAGES) {
    if (!body[lang]) throw new Error(`missing or empty <!-- ${lang} --> section`);
  }

  return { ...head, body: body as Record<Language, string> };
}

/** Orders release versions newest first: v26.12.1 before v26.12.0 before v26.9.3. */
export function compareVersionsDesc(a: string, b: string): number {
  const pa = a.slice(1).split('.').map(Number);
  const pb = b.slice(1).split('.').map(Number);
  for (let i = 0; i < 3; i++) if (pa[i] !== pb[i]) return pb[i] - pa[i];
  return 0;
}
