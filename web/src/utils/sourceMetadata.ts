/**
 * The metadata list a Git source writes in place of a Markdown file's YAML
 * front matter (go-backend/internal/gitrepo/frontmatter.go, keep both in step):
 *
 *     # Title            ← only when the body has no such heading
 *
 *     - Kategorie: Einstieg & Knowledge Bases
 *     - Stichwörter: Startseite, Einstiegsfragen, RAG
 *
 *     ## The article …
 *
 * Only a passage that starts with it (the file's first chunk) carries it. The
 * source panel shows it as a header with the category and keywords as chips
 * instead of as a bullet list.
 */

/** Labels the backend writes for well-known front-matter keys → translation key. */
const LABEL_KEYS: Record<string, string> = {
    Kategorie: 'sourceMetaCategory',
    Kategorien: 'sourceMetaCategories',
    Stichwörter: 'sourceMetaKeywords',
    Schlagwörter: 'sourceMetaTags',
    Beschreibung: 'sourceMetaDescription',
    Zusammenfassung: 'sourceMetaSummary',
    Autor: 'sourceMetaAuthor',
    Autoren: 'sourceMetaAuthors',
    Datum: 'sourceMetaDate',
    Aktualisiert: 'sourceMetaUpdated',
    Zielgruppe: 'sourceMetaAudience',
    Quelle: 'sourceMetaSource',
    Quellen: 'sourceMetaSources',
    Sprache: 'sourceMetaLanguage',
    Ordner: 'sourceMetaFolder',
};

/** The translation key of a label the backend writes, or undefined (own keys only: a repo may use `__proto__`). */
export function sourceMetaLabelKey(label: string): string | undefined {
    return Object.hasOwn(LABEL_KEYS, label) ? LABEL_KEYS[label] : undefined;
}

/** Fields whose comma-separated values are keywords (shown as chips). */
const KEYWORD_LABELS = new Set(['Stichwörter', 'Schlagwörter']);

/**
 * Fields shown as chips of their own: the category (one value, kept whole —
 * „Dateien, Ordner & Uploads" is one category) and categories (a list).
 */
const CHIP_LABELS: Record<string, 'one' | 'list'> = { Kategorie: 'one', Kategorien: 'list' };

/** A field's values as written, deduplicated: comma-separated for a list. */
function splitValues(value: string, list: boolean): string[] {
    const out: string[] = [];
    for (const v of list ? value.split(',') : [value]) {
        const t = v.trim();
        if (t && !out.includes(t)) out.push(t);
    }
    return out;
}

const ITEM_RE = /^- ([^:\n]{1,60}): (.+)$/;
// The backend writes the title as a level-1 heading only; a list under any
// other heading ("## Literatur" + "- Quelle: …") is the article's content.
const TITLE_RE = /^#\s/;

export interface SourceMetadataField {
    /** The label as written ("Kategorie"); translate via sourceMetaLabelKey. */
    label: string;
    value: string;
    /** The values as chips (a category), or undefined for plain text. */
    chips?: string[];
}

export interface SourceMetadata {
    /** Fields other than keywords, in written order. */
    fields: SourceMetadataField[];
    /** The keywords, in written order, without duplicates. */
    keywords: string[];
    /** The label the keywords were written under ("Stichwörter"), if any. */
    keywordLabel?: string;
    /** Rune offsets of the list in the passage ([start, end)), for blanking it. */
    start: number;
    end: number;
}

/**
 * The metadata list at the start of `content` (after an optional heading), or
 * null. The list counts only when at least one item has a label the backend
 * writes, so an ordinary leading bullet list stays content.
 */
export function parseSourceMetadata(content: string): SourceMetadata | null {
    const lines = content.split('\n');
    let i = 0;
    let offset = 0; // in UTF-16 units; converted to runes at the end
    const advance = () => { offset += lines[i].length + 1; i++; };
    while (i < lines.length && lines[i].trim() === '') advance();
    if (i < lines.length && TITLE_RE.test(lines[i])) {
        advance();
        while (i < lines.length && lines[i].trim() === '') advance();
    }
    const startUnits = offset;
    const items: SourceMetadataField[] = [];
    while (i < lines.length) {
        const m = ITEM_RE.exec(lines[i].replace(/\r$/, ''));
        if (!m) break;
        items.push({ label: m[1].trim(), value: m[2].trim() });
        advance();
    }
    // The list must end the block: a blank line, or the end of the passage.
    if (items.length === 0 || (i < lines.length && lines[i].trim() !== '')) return null;
    if (!items.some(f => sourceMetaLabelKey(f.label) !== undefined)) return null;
    const endUnits = Math.min(offset, content.length);

    const fields: SourceMetadataField[] = [];
    const keywords: string[] = [];
    let keywordLabel: string | undefined;
    for (const f of items) {
        if (KEYWORD_LABELS.has(f.label)) {
            keywordLabel ??= f.label;
            for (const kw of splitValues(f.value, true)) {
                if (!keywords.includes(kw)) keywords.push(kw);
            }
        } else if (Object.hasOwn(CHIP_LABELS, f.label)) {
            fields.push({ ...f, chips: splitValues(f.value, CHIP_LABELS[f.label] === 'list') });
        } else {
            fields.push(f);
        }
    }
    return {
        fields,
        keywords,
        keywordLabel,
        start: [...content.slice(0, startUnits)].length,
        end: [...content.slice(0, endUnits)].length,
    };
}

/**
 * `content` with the metadata list replaced by blank space of the same rune
 * length (line breaks kept), so citation span offsets still point at the same
 * text and Markdown reads the gap as blank lines.
 */
export function blankSourceMetadata(content: string, meta: SourceMetadata): string {
    const runes = [...content];
    for (let r = meta.start; r < meta.end && r < runes.length; r++) {
        if (runes[r] !== '\n') runes[r] = ' ';
    }
    return runes.join('');
}
