import type { Language } from '../i18n/translations';

const locale = (language: Language) => (language === 'en' ? 'en-GB' : 'de-DE');

/** `YYYY-MM-DD` as a local date: a date-only string parses as UTC otherwise. */
function localDate(date: string): Date {
  const [y, m, d] = date.split('-').map(Number);
  return new Date(y, (m ?? 1) - 1, d ?? 1);
}

/** A release day as the reader says it: „11. Dezember 2026" / "11 December 2026". */
export function formatReleaseDate(date: string, language: Language): string {
  return localDate(date).toLocaleDateString(locale(language), { day: 'numeric', month: 'long', year: 'numeric' });
}

/** A release day's month: „Dezember 2026" / "December 2026". */
export function formatReleaseMonth(date: string, language: Language): string {
  return localDate(date).toLocaleDateString(locale(language), { month: 'long', year: 'numeric' });
}
