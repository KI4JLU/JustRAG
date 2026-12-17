import { formatTimestamp, type SpeakerBlock } from './blocks';

/*
 * How the full transcript is laid out — on screen and in its files (ki-chat's export „Formatierung“,
 * `ExportManager.js`): with or without names, times, avatars and speech bubbles, the speakers named
 * or anonymised, in the order spoken or grouped by speaker, some speakers left out. The same format
 * makes the preview, the Word/PDF/Markdown/TXT files and the copy.
 */

export type FormatOrder = 'chronological' | 'speaker';

export interface TranscriptFormat {
  /** The speakers' names over their words. */
  speakers: boolean;
  /** `[hh:mm:ss]` — over a block, or before each statement when grouped by speaker. */
  timestamps: boolean;
  /** A dot in the speaker's colour (on screen only). */
  avatars: boolean;
  /** Each block framed as a speech bubble, else a rule below it (on screen only). */
  bubbles: boolean;
  /** „Sprecher 1“, „Sprecher 2“ … in the order they first speak, instead of the names. */
  anonymize: boolean;
  order: FormatOrder;
  /** The speakers left out, by their name (`speakerName`). */
  hidden: readonly string[];
}

export const PRESET_IDS = ['dialog', 'reading', 'timecodes', 'bySpeaker', 'plain'] as const;
export type PresetId = (typeof PRESET_IDS)[number];

/** ki-chat's five presets, the same switches. Anonymised in none; no speaker left out. */
export const PRESETS: Record<PresetId, Omit<TranscriptFormat, 'hidden'>> = {
  dialog: { speakers: true, timestamps: true, avatars: true, bubbles: true, anonymize: false, order: 'chronological' },
  reading: { speakers: true, timestamps: false, avatars: false, bubbles: false, anonymize: false, order: 'chronological' },
  timecodes: { speakers: false, timestamps: true, avatars: false, bubbles: false, anonymize: false, order: 'chronological' },
  bySpeaker: { speakers: true, timestamps: false, avatars: false, bubbles: false, anonymize: false, order: 'speaker' },
  plain: { speakers: false, timestamps: false, avatars: false, bubbles: false, anonymize: false, order: 'chronological' },
};

export const DEFAULT_FORMAT: TranscriptFormat = { ...PRESETS.dialog, hidden: [] };

/** The preset a format is, if its switches are exactly one's and no speaker is left out; else `null` („Benutzerdefiniert“). */
export function presetOf(format: TranscriptFormat): PresetId | null {
  if (format.hidden.length > 0) return null;
  return (
    PRESET_IDS.find((id) => {
      const preset = PRESETS[id];
      return (Object.keys(preset) as (keyof typeof preset)[]).every((key) => preset[key] === format[key]);
    }) ?? null
  );
}

/** A format read back from storage: anything missing or of the wrong kind is the default's. */
export function readFormat(value: unknown): TranscriptFormat {
  if (typeof value !== 'object' || value === null) return DEFAULT_FORMAT;
  const raw = value as Record<string, unknown>;
  const flag = (key: 'speakers' | 'timestamps' | 'avatars' | 'bubbles' | 'anonymize'): boolean =>
    typeof raw[key] === 'boolean' ? (raw[key] as boolean) : DEFAULT_FORMAT[key];
  return {
    speakers: flag('speakers'),
    timestamps: flag('timestamps'),
    avatars: flag('avatars'),
    bubbles: flag('bubbles'),
    anonymize: flag('anonymize'),
    order: raw.order === 'speaker' ? 'speaker' : 'chronological',
    hidden: Array.isArray(raw.hidden) ? raw.hidden.filter((item): item is string => typeof item === 'string') : [],
  };
}

/** One statement of a formatted block: its time when it is shown, and its text. */
export interface FormattedLine {
  time: string | null;
  text: string;
}

/** A block as the format shows it: who (or nobody), when (or never), and what. */
export interface FormattedBlock {
  key: string;
  /** The name shown, or `null` when names are off. */
  name: string | null;
  /** The speaker's place by first appearance (for the colour of the avatar). */
  speakerIndex: number;
  /** The first block of the speaker, for the speaker's own colour. */
  source: SpeakerBlock;
  /** The block's time over it (chronological), or `null` (off, or grouped: then each line has its own). */
  time: string | null;
  lines: FormattedLine[];
}

/**
 * The blocks as the format lays them out. `speakerName` names a block's speaker; `anonymous(n)` is
 * the name of the n-th speaker (from 1) when anonymised.
 */
export function formatBlocks(
  blocks: readonly SpeakerBlock[],
  format: TranscriptFormat,
  speakerName: (block: SpeakerBlock) => string,
  anonymous: (n: number) => string,
): FormattedBlock[] {
  const hidden = new Set(format.hidden);
  const shown = blocks.filter((block) => !hidden.has(speakerName(block)));
  // Anonymous numbers by first appearance among the speakers shown (ki-chat).
  const numbers = new Map<string, number>();
  for (const block of shown) {
    const name = speakerName(block);
    if (!numbers.has(name)) numbers.set(name, numbers.size + 1);
  }
  const display = (block: SpeakerBlock): string | null => {
    if (!format.speakers) return null;
    const name = speakerName(block);
    return format.anonymize ? anonymous(numbers.get(name) ?? 1) : name;
  };

  if (format.order === 'speaker') {
    const groups = new Map<string, SpeakerBlock[]>();
    for (const block of shown) {
      const name = speakerName(block);
      groups.set(name, [...(groups.get(name) ?? []), block]);
    }
    return [...groups.entries()].map(([name, own]) => ({
      key: `speaker-${name}`,
      name: display(own[0]!),
      speakerIndex: own[0]!.speakerIndex,
      source: own[0]!,
      time: null,
      lines: own.map((block) => ({ time: format.timestamps ? formatTimestamp(block.start) : null, text: block.text })),
    }));
  }
  return shown.map((block) => ({
    key: `block-${block.index}`,
    name: display(block),
    speakerIndex: block.speakerIndex,
    source: block,
    time: format.timestamps ? formatTimestamp(block.start) : null,
    lines: [{ time: null, text: block.text }],
  }));
}

/** A block's head line: `[time] Name`, `[time]`, `Name` — or nothing. */
function head(block: FormattedBlock): string {
  return [block.time ? `[${block.time}]` : '', block.name ?? ''].filter(Boolean).join(' ');
}

const lineText = (line: FormattedLine): string => (line.time ? `[${line.time}] ${line.text}` : line.text);

/**
 * The formatted transcript as plain text (TXT, the copy, and the record Word and PDF are made from):
 * a block's head line ending in a colon, its statements under it, a blank line between blocks.
 */
export function formattedText(blocks: readonly FormattedBlock[]): string {
  if (blocks.length === 0) return '';
  const parts = blocks.map((block) => {
    const top = head(block);
    const body = block.lines.map(lineText).join('\n');
    return top ? `${top}:\n${body}` : body;
  });
  return `${parts.join('\n\n')}\n`;
}

/** The formatted transcript as Markdown: the title, a block's name in bold beside its time, its statements. */
export function formattedMarkdown(title: string, blocks: readonly FormattedBlock[]): string {
  const parts = blocks.map((block) => {
    const top = [block.name ? `**${block.name}**` : '', block.time ? `[${block.time}]` : ''].filter(Boolean).join(' ');
    const body = block.lines.map(lineText).join('\n\n');
    return top ? `${top}\n\n${body}` : body;
  });
  return `# ${title}\n\n${parts.join('\n\n')}\n`;
}
