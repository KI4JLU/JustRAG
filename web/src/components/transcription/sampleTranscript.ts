import type { Segment } from './types';

/*
 * The example the Export tab shows before the user has a transcript of their own (the Atlas proposal's
 * „Beispielinhalt"): a short meeting of three named speakers, so every document — full text, subtitles,
 * raw data — has a real preview and a template can be tried out on it. Never sent to the server and
 * never downloaded.
 */

/** The example's name in the preview and in the template editor's facts. */
export const SAMPLE_NAME = 'Beispieltranskript';

export const SAMPLE_LANGUAGE = 'de';

export const SAMPLE_SEGMENTS: readonly Segment[] = [
  { id: 0, start: 0, end: 6.5, speaker: 'Frau Becker', text: 'Guten Morgen und herzlich willkommen zur Sitzung des Studienausschusses.' },
  { id: 1, start: 6.5, end: 12, speaker: 'Frau Becker', text: 'Wir haben heute drei Punkte: die Evaluation, das Budget und die Prüfungstermine.' },
  { id: 2, start: 12, end: 20, speaker: 'Herr Aydin', text: 'Danke. Ich beginne mit der Evaluation des Wintersemesters.' },
  { id: 3, start: 20, end: 31, speaker: 'Herr Aydin', text: 'Die Rücklaufquote lag bei 62 Prozent, deutlich mehr als im letzten Semester.' },
  { id: 4, start: 31, end: 38, speaker: 'Dr. Weber', text: 'Werden die Freitexte ebenfalls ausgewertet?' },
  { id: 5, start: 38, end: 47, speaker: 'Herr Aydin', text: 'Ja, sie werden codiert und bis Ende des Monats ausgewertet.' },
  { id: 6, start: 47, end: 56, speaker: 'Frau Becker', text: 'Gut. Dann zum Budget: Für das nächste Jahr stehen 40.000 Euro für Tutorien bereit.' },
  { id: 7, start: 56, end: 64, speaker: 'Dr. Weber', text: 'Ich schlage vor, einen Teil davon für die Schreibberatung zu verwenden.' },
  { id: 8, start: 64, end: 71, speaker: 'Frau Becker', text: 'Einverstanden. Wir halten fest: 10.000 Euro gehen an die Schreibberatung.' },
  { id: 9, start: 71, end: 80, speaker: 'Herr Aydin', text: 'Zu den Prüfungsterminen: Die Klausurwoche beginnt am 9. Februar.' },
  { id: 10, start: 80, end: 87, speaker: 'Frau Becker', text: 'Danke. Bis zur nächsten Sitzung verschickt Herr Aydin den Evaluationsbericht.' },
];

/** The example's length in seconds: where its last segment ends. */
export const SAMPLE_DURATION = SAMPLE_SEGMENTS[SAMPLE_SEGMENTS.length - 1]!.end;
