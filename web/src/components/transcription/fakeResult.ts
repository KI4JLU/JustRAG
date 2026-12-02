import type { JobResult } from './types';

/*
 * What the in-memory server answers for a completed job: a conversation of two named speakers and a
 * stretch the engine could not assign (`speaker: null`), 94 seconds long.
 */

export const FAKE_DURATION_SECONDS = 94;

export const FAKE_RESULT: JobResult = {
  language: 'de',
  segments: [
    { id: 0, start: 0, end: 7.5, speaker: 'Frau Becker', text: 'Guten Morgen und herzlich willkommen zur heutigen Sitzung.' },
    { id: 1, start: 7.5, end: 15, speaker: 'Frau Becker', text: 'Wir haben drei Punkte auf der Tagesordnung.' },
    { id: 2, start: 15, end: 24, speaker: 'Herr Aydin', text: 'Danke. Ich würde gern mit dem Bericht zur Evaluation beginnen.' },
    { id: 3, start: 24, end: 36, speaker: 'Herr Aydin', text: 'Die Rücklaufquote lag bei 62 Prozent, das ist mehr als im letzten Semester.' },
    { id: 4, start: 36, end: 44, speaker: 'Frau Becker', text: 'Das ist eine gute Nachricht. Gibt es dazu Fragen?' },
    // A pause of four seconds, then speech the engine could not assign to a voice.
    { id: 5, start: 48, end: 54, speaker: null, text: 'Eine Frage zur Auswertung der Freitexte.' },
    { id: 6, start: 54, end: 60, speaker: null, text: 'Werden die auch ausgewertet?' },
    { id: 7, start: 62, end: 72, speaker: 'Herr Aydin', text: 'Ja, die Freitexte werden codiert und bis Ende des Monats ausgewertet.' },
    { id: 8, start: 72, end: 83, speaker: 'Frau Becker', text: 'Wunderbar. Dann kommen wir zum zweiten Punkt, dem Budget für das nächste Jahr.' },
    { id: 9, start: 83, end: 94, speaker: 'Frau Becker', text: 'Dazu liegt Ihnen eine Übersicht vor, die ich kurz erläutere.' },
  ],
};
