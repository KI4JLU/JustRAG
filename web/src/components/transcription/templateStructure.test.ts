import { describe, expect, it } from 'vitest';
import { templateSummary } from './templateStructure';
import type { Template } from './types';

const template = (structure: Template['structure']): Template => ({
  id: 't',
  name: 'Vorlage',
  description: 'Was die Vorlage tut.',
  builtIn: true,
  structure,
});

describe('templateSummary', () => {
  it('names the sections a template writes, in order', () => {
    expect(
      templateSummary(
        template([
          { type: 'heading', level: 1, text: '{{title}}' },
          { type: 'section', heading: 'Zusammenfassung', instruction: 'a' },
          { type: 'section', heading: 'To-dos', instruction: 'b' },
        ]),
      ),
    ).toBe('Zusammenfassung · To-dos');
  });

  it('falls back on the description when no section has a heading', () => {
    expect(templateSummary(template([{ type: 'section', heading: '', instruction: 'a' }]))).toBe('Was die Vorlage tut.');
  });
});
