import type { Template } from './types';

/*
 * The summary templates the in-memory server has: the built-in ones of JLU Campus (kiChat's, German
 * in either language), and one of the user's own to show the difference. `{{title}}`, `{{date}}`,
 * `{{participants}}` and `{{duration}}` are filled by whoever writes the summary.
 */

export const FAKE_TEMPLATES: Template[] = [
  {
    id: 'legacy',
    name: 'Standard-Protokoll',
    description: 'Das standardmäßige HAWKI-Ergebnisprotokoll.',
    builtIn: true,
    structure: [
      {
        type: 'section',
        heading: '',
        instruction: 'Erstelle ein professionelles Ergebnisprotokoll mit Thema, Teilnehmern, Kernaussagen, Beschlüssen und offenen Punkten.',
      },
    ],
  },
  {
    id: 'focus-group',
    name: 'Fokusgruppe',
    description: 'Analyse von Gruppendiskussionen und Moderationsrunden.',
    builtIn: true,
    structure: [
      { type: 'heading', level: 1, text: 'Fokusgruppe: {{title}}' },
      { type: 'text', text: 'Datum: {{date}} · Teilnehmer: {{participants}}' },
      { type: 'section', heading: 'Diskussion', instruction: 'Fasse den Verlauf der Diskussion und die verschiedenen Meinungen zusammen.' },
      { type: 'section', heading: 'Moderation', instruction: 'Analysiere die Rolle der Moderation und den Leitfaden.' },
      { type: 'section', heading: 'Kernthemen', instruction: 'Identifiziere die zentralen Themen und Erkenntnisse aus der Gruppenbefragung.' },
    ],
  },
  {
    id: 'interview',
    name: 'Interview',
    description: 'Auswertung von Einzelinterviews mit Fokus auf Zitate und Themen.',
    builtIn: true,
    structure: [
      { type: 'heading', level: 1, text: 'Interview: {{title}}' },
      { type: 'text', text: 'Datum: {{date}} · Teilnehmer: {{participants}}' },
      { type: 'section', heading: 'Kernaussagen', instruction: 'Fasse die Hauptthemen und wichtigsten Kernaussagen des Interviews zusammen.' },
      { type: 'section', heading: 'Zitate', instruction: 'Extrahiere besonders prägnante und repräsentative Zitate aus dem Gespräch.' },
      { type: 'section', heading: 'Themen', instruction: 'Gliedere das Gespräch in die behandelten Themenschwerpunkte.' },
    ],
  },
  {
    id: 'meeting-protocol',
    name: 'Meeting-Protokoll',
    description: 'Strukturiertes Protokoll für Meetings und Teambesprechungen.',
    builtIn: true,
    structure: [
      { type: 'heading', level: 1, text: 'Meeting-Protokoll: {{title}}' },
      { type: 'text', text: 'Datum: {{date}} · Dauer: {{duration}}' },
      { type: 'text', text: 'Teilnehmer: {{participants}}' },
      { type: 'section', heading: 'Ergebnisse', instruction: 'Fasse die wichtigsten Ergebnisse des Meetings zusammen.' },
      { type: 'section', heading: 'Beschlüsse', instruction: 'Liste alle getroffenen Beschlüsse und Vereinbarungen als Stichpunkte.' },
      { type: 'section', heading: 'To-dos', instruction: 'Erstelle eine To-do-Liste mit Aufgaben, Zuständigkeiten und Fristen.' },
    ],
  },
  {
    id: 'mein-interview-format',
    name: 'Mein Interview-Format',
    description: 'Benutzerdefiniertes Format für strukturierte Interviews.',
    builtIn: true,
    structure: [
      { type: 'heading', level: 1, text: '{{title}}' },
      { type: 'text', text: 'Datum: {{date}} · {{participants}}' },
      { type: 'section', heading: 'Zusammenfassung', instruction: 'Fasse das Gespräch in 3–4 Sätzen zusammen.' },
      { type: 'section', heading: 'Wichtigste Entscheidungen', instruction: 'Liste alle Entscheidungen als Stichpunkte.' },
      { type: 'section', heading: 'Offene Aufgaben', instruction: 'Extrahiere To-dos mit verantwortlicher Person.' },
    ],
  },
  {
    id: 'eigene-vorlage',
    // The Atlas proposal's example of an own template.
    name: 'Mein Sitzungsprotokoll',
    description: 'Meine Vorlage für Sitzungsprotokolle.',
    builtIn: false,
    structure: [
      { type: 'heading', level: 1, text: '{{title}}' },
      { type: 'text', text: 'Datum: {{date}} · {{participants}}' },
      { type: 'section', heading: 'Zusammenfassung', instruction: 'Fasse die Sitzung in 3–4 Sätzen zusammen.' },
      { type: 'section', heading: 'Entscheidungen', instruction: 'Liste die getroffenen Entscheidungen als Stichpunkte.' },
      { type: 'section', heading: 'Aufgaben', instruction: 'Liste die Aufgaben mit verantwortlicher Person.' },
    ],
  },
];
