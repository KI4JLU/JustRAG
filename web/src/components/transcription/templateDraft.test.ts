import { describe, expect, it } from 'vitest';
import {
  draftInput,
  draftProblem,
  insertToken,
  moveBlock,
  newTemplateDraft,
  removeBlock,
  templateDraft,
  toEditorBlocks,
  toStructure,
  updateBlock,
  TEMPLATE_BLOCKS_MAX,
  type EditorBlock,
} from './templateDraft';
import type { Template } from './types';

const texts = { name: 'Neu', datesLine: 'Datum: {{date}}', sectionHeading: 'Zusammenfassung', sectionInstruction: 'Fasse zusammen.' };

const own: Template = {
  id: 'own-7',
  name: 'Meine',
  description: 'Kurz',
  builtIn: false,
  structure: [
    { type: 'heading', level: 2, text: 'Titel' },
    { type: 'section', id: 'a', heading: 'Eins', instruction: 'Schreibe eins.' },
    { type: 'section', id: 'a', heading: 'Zwei', instruction: 'Schreibe zwei.' },
    { type: 'divider' },
  ],
};

describe('templateDraft', () => {
  it('gives every block its own key, and a section keeps its saved id only while that is unique', () => {
    const blocks = toEditorBlocks(own.structure);
    expect(new Set(blocks.map((block) => block.key)).size).toBe(4);
    expect(blocks[1]!.key).toBe('a');
    expect(blocks[2]!.key).not.toBe('a');
  });

  it('writes the blocks back in order, a section with its key as id and no editor key elsewhere', () => {
    const structure = toStructure(toEditorBlocks(own.structure));
    expect(structure[0]).toEqual({ type: 'heading', level: 2, text: 'Titel' });
    expect(structure[1]).toEqual({ type: 'section', id: 'a', heading: 'Eins', instruction: 'Schreibe eins.' });
    expect(structure[3]).toEqual({ type: 'divider' });
    // A section's id is unique again after the round trip.
    const ids = structure.flatMap((block) => (block.type === 'section' ? [block.id] : []));
    expect(new Set(ids).size).toBe(2);
  });

  it('starts a new template with the title, a line of facts and one section', () => {
    const draft = newTemplateDraft(texts);
    expect(draft.id).toBeNull();
    expect(draft.blocks.map((block) => block.type)).toEqual(['heading', 'text', 'section']);
    expect(draft.blocks[0]).toMatchObject({ type: 'heading', level: 1, text: '{{title}}' });
  });

  it('opens an own template as it is, and a built-in one as a copy under a new name', () => {
    expect(templateDraft(own, (name) => `${name} (Kopie)`)).toMatchObject({ id: 'own-7', name: 'Meine', description: 'Kurz' });
    expect(templateDraft({ ...own, builtIn: true }, (name) => `${name} (Kopie)`)).toMatchObject({ id: null, name: 'Meine (Kopie)' });
  });

  it('moves a block by one place, and leaves the list at its ends', () => {
    const blocks = toEditorBlocks(own.structure);
    expect(moveBlock(blocks, 1, -1).map((block) => block.type)).toEqual(['section', 'heading', 'section', 'divider']);
    expect(moveBlock(blocks, 0, -1)).toEqual(blocks);
    expect(moveBlock(blocks, 3, 1)).toEqual(blocks);
    // The list it was given is not changed.
    expect(blocks[0]!.type).toBe('heading');
  });

  it('removes and changes a block by its key, keeping the type', () => {
    const blocks = toEditorBlocks(own.structure);
    const key = blocks[0]!.key;
    expect(removeBlock(blocks, key)).toHaveLength(3);
    const changed = updateBlock(blocks, key, { text: 'Anders' } as Partial<EditorBlock>);
    expect(changed[0]).toMatchObject({ type: 'heading', text: 'Anders', key });
  });

  it('puts a token in place of the selection, and at the end without one', () => {
    expect(insertToken('Datum: ', null, null, '{{date}}')).toEqual({ value: 'Datum: {{date}}', cursor: 15 });
    expect(insertToken('Hallo Welt', 6, 10, '{{title}}')).toEqual({ value: 'Hallo {{title}}', cursor: 15 });
    // A selection beyond the text is cut to it.
    expect(insertToken('ab', 5, 9, 'X')).toEqual({ value: 'abX', cursor: 3 });
  });

  it('names the first thing that stops a save', () => {
    const blocks = newTemplateDraft(texts).blocks;
    expect(draftProblem({ name: '  ', blocks })).toBe('name');
    expect(draftProblem({ name: 'A', blocks: [] })).toBe('empty');
    expect(draftProblem({ name: 'A', blocks: [...blocks, { type: 'section', heading: '', instruction: ' ', key: 'x' }] })).toBe('noInstruction');
    const many = Array.from({ length: TEMPLATE_BLOCKS_MAX + 1 }, (_unused, index): EditorBlock => ({ type: 'divider', key: `k${index}` }));
    expect(draftProblem({ name: 'A', blocks: many })).toBe('tooManyBlocks');
    expect(draftProblem({ name: 'A', blocks })).toBeNull();
  });

  it('sends the name and description trimmed', () => {
    const draft = { ...newTemplateDraft(texts), name: '  Neu  ', description: ' x ' };
    expect(draftInput(draft)).toMatchObject({ name: 'Neu', description: 'x' });
    expect(draftInput(draft).structure).toHaveLength(3);
  });
});
