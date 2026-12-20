import type { Template, TemplateBlock } from './types';

/*
 * What a template says about its summary, read without the model: the headings of the sections the
 * model will write (the preview „Das wird erstellt“) and the placeholders of its blocks.
 */

/** The headings of the sections the model writes, in order; a section without a heading has none. */
export function sectionHeadings(template: Pick<Template, 'structure'>): string[] {
  return template.structure.flatMap((block) => (block.type === 'section' && block.heading.trim() !== '' ? [block.heading.trim()] : []));
}

export interface PlaceholderValues {
  title: string;
  date: string;
  participants: string;
  duration: string;
}

/** Fills `{{title}}`, `{{date}}`, `{{participants}}` and `{{duration}}`; a text without them is kept. */
export function fillPlaceholders(text: string, values: PlaceholderValues): string {
  return text.replace(/\{\{\s*(title|date|participants|duration)\s*\}\}/g, (_, key: keyof PlaceholderValues) => values[key]);
}

/** The block as Markdown, placeholders filled; a section is its heading and what the model wrote. */
export function blockMarkdown(block: TemplateBlock, values: PlaceholderValues, written: (instruction: string) => string): string {
  switch (block.type) {
    case 'heading':
      return `${'#'.repeat(block.level)} ${fillPlaceholders(block.text, values)}`;
    case 'text':
      return fillPlaceholders(block.text, values);
    case 'divider':
      return '---';
    case 'section':
      return `${block.heading.trim() ? `## ${fillPlaceholders(block.heading, values)}\n\n` : ''}${written(block.instruction)}`;
  }
}

/** What a card says of a template: the sections it writes, else its description. */
export function templateSummary(template: Template): string {
  const headings = sectionHeadings(template);
  return headings.length > 0 ? headings.join(' · ') : template.description;
}

/** The templates whose name, description or sections contain the search (any case). */
export function matchingTemplates(templates: readonly Template[], query: string): Template[] {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return [...templates];
  return templates.filter((template) =>
    [template.name, template.description, ...sectionHeadings(template)].some((text) => text.toLocaleLowerCase().includes(needle)),
  );
}
