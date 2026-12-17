import type { TranscriptionLanguage } from './types';

/** The language choices' labels; the recording card's menu uses them too. */
export const LANGUAGE_KEYS: Record<TranscriptionLanguage, string> = {
  auto: 'transcriptionLanguageAuto',
  de: 'transcriptionLanguageDe',
  en: 'transcriptionLanguageEn',
};
