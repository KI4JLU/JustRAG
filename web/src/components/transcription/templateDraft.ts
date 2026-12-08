import type { Template, TemplateBlock, TemplateInput } from './types';

/*
 * A summary template while the user edits it: blocks with a key (for the list and the focus), the
 * moves that change their order, and what is checked before the template is sent. No server and no
 * React in here, so it is tested on its own.
 */

/** The contract's limits (docs/api-contracts/transcription.md); the server checks them again. */
export const TEMPLATE_NAME_MAX = 255;
export const TEMPLATE_TEXT_MAX = 5000;
export const TEMPLATE_BLOCKS_MAX = 100;

export type EditorBlock = TemplateBlock & { key: string };
export type SectionBlock = Extract<EditorBlock, { type: 'section' }>;

/** What the editor works on. */
export interface TemplateDraft {
  /** `null` for a new template or a copy of a built-in one: saving makes it then. */
  id: string | null;
  name: string;
  description: string;
  blocks: EditorBlock[];
}

/** The placeholders the server fills in a block's text. */
export const PLACEHOLDERS = ['title', 'date', 'participants', 'duration'] as const;
export type Placeholder = (typeof PLACEHOLDERS)[number];

export function placeholderToken(placeholder: Placeholder): string {
  return `{{${placeholder}}}`;
}

let counter = 0;
/** A key unique within the page. */
export function blockKey(): string {
  counter += 1;
  return `b${counter.toString(36)}${Math.random().toString(36).slice(2, 8)}`;
}

/** Keys for a template's blocks: a section keeps its saved id while that is unique. */
export function toEditorBlocks(structure: readonly TemplateBlock[]): EditorBlock[] {
  const used = new Set<string>();
  return structure.map((block) => {
    const saved = block.type === 'section' ? block.id : undefined;
    const key = saved && !used.has(saved) ? saved : blockKey();
    used.add(key);
    return { ...block, key };
  });
}

/** The blocks as they are sent, in order; a section keeps its key as its id. */
export function toStructure(blocks: readonly EditorBlock[]): TemplateBlock[] {
  return blocks.map((block): TemplateBlock => {
    switch (block.type) {
      case 'heading':
        return { type: 'heading', level: block.level, text: block.text };
      case 'text':
        return { type: 'text', text: block.text };
      case 'divider':
        return { type: 'divider' };
      case 'section':
        return { type: 'section', id: block.key, heading: block.heading, instruction: block.instruction };
    }
  });
}

/** Swaps a block with its neighbour above (`-1`) or below (`1`); at an end nothing moves. */
export function moveBlock(blocks: readonly EditorBlock[], index: number, direction: -1 | 1): EditorBlock[] {
  const target = index + direction;
  if (index < 0 || index >= blocks.length || target < 0 || target >= blocks.length) return [...blocks];
  const next = [...blocks];
  [next[index], next[target]] = [next[target]!, next[index]!];
  return next;
}

export function removeBlock(blocks: readonly EditorBlock[], key: string): EditorBlock[] {
  return blocks.filter((block) => block.key !== key);
}

/** Changes one block, keeping its key and type. */
export function updateBlock(blocks: readonly EditorBlock[], key: string, change: Partial<Omit<EditorBlock, 'key' | 'type'>>): EditorBlock[] {
  return blocks.map((block) => (block.key === key ? ({ ...block, ...change } as EditorBlock) : block));
}

/** The texts a new template starts with (in the user's language). */
export interface NewTemplateTexts {
  name: string;
  datesLine: string;
  sectionHeading: string;
  sectionInstruction: string;
}

/** A new template: the title as heading, date and participants as text, and one summary section. */
export function newTemplateDraft(texts: NewTemplateTexts): TemplateDraft {
  return {
    id: null,
    name: texts.name,
    description: '',
    blocks: toEditorBlocks([
      { type: 'heading', level: 1, text: placeholderToken('title') },
      { type: 'text', text: texts.datesLine },
      { type: 'section', heading: texts.sectionHeading, instruction: texts.sectionInstruction },
    ]),
  };
}

/** A template opened in the editor: the user's own as it is, a built-in one as a copy under a new name. */
export function templateDraft(template: Template, copyName: (name: string) => string): TemplateDraft {
  return {
    id: template.builtIn ? null : template.id,
    name: template.builtIn ? copyName(template.name) : template.name,
    description: template.description,
    blocks: toEditorBlocks(template.structure),
  };
}

/** A token put in place of a field's selection; the cursor goes behind it. */
export function insertToken(
  value: string,
  selectionStart: number | null,
  selectionEnd: number | null,
  token: string,
): { value: string; cursor: number } {
  const start = Math.min(value.length, Math.max(0, selectionStart ?? value.length));
  const end = Math.min(value.length, Math.max(start, selectionEnd ?? start));
  return { value: value.slice(0, start) + token + value.slice(end), cursor: start + token.length };
}

export type DraftProblem = 'name' | 'empty' | 'tooManyBlocks' | 'noInstruction';

/**
 * What stops a draft from being saved: no name, no block, too many blocks, or an AI section with
 * nothing to tell the model. The first problem only; `null` when it can be saved.
 */
export function draftProblem(draft: Pick<TemplateDraft, 'name' | 'blocks'>): DraftProblem | null {
  if (draft.name.trim() === '') return 'name';
  if (draft.blocks.length === 0) return 'empty';
  if (draft.blocks.length > TEMPLATE_BLOCKS_MAX) return 'tooManyBlocks';
  if (draft.blocks.some((block) => block.type === 'section' && block.instruction.trim() === '')) return 'noInstruction';
  return null;
}

/** What is sent to save a draft. */
export function draftInput(draft: TemplateDraft): TemplateInput {
  return { name: draft.name.trim(), description: draft.description.trim(), structure: toStructure(draft.blocks) };
}
