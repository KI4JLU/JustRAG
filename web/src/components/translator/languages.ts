import {
  TRANSLATOR_LANGUAGES,
  type TextMode,
  type TranslatorLanguage,
} from './types';
import { userErrorMessage } from '../../utils/userErrors';

export interface LanguageOption {
  code: TranslatorLanguage;
  name: string;
}

/**
 * The translator's languages in their fixed order (English variants first), named in the UI
 * language. The order does not follow the names, so it stays the same in every UI language.
 * `offered` narrows the list to what the server reports.
 */
export function languageOptions(t: (key: string) => string, offered?: readonly { code: string }[]): LanguageOption[] {
  const codes = TRANSLATOR_LANGUAGES.filter((code) => !offered || offered.some((o) => o.code === code));
  return codes.map((code) => ({ code, name: t(languageNameKey(code)) }));
}

/** Translation key of a language's name. */
export const languageNameKey = (code: TranslatorLanguage): string => `translatorLang_${code.replace('-', '_')}`;

/** A source language: `auto` lets the translator detect it. */
export type SourceLanguage = TranslatorLanguage | 'auto';

/** The UI languages the app speaks; the preferred target defaults to the other one. */
export type UiLanguage = 'de' | 'en';

/** A language without its regional variant: British and American English are both `en`. */
export const baseLanguage = (code: TranslatorLanguage): string => code.split('-')[0]!;

/**
 * Whether two languages are the same language, regional variants included. Source and target
 * of a translation never are.
 */
export function sameLanguage(a: TranslatorLanguage, b: TranslatorLanguage): boolean {
  return baseLanguage(a) === baseLanguage(b);
}

/** The translator language of a UI language: English is British English. */
const uiTarget = (ui: UiLanguage): TranslatorLanguage => (ui === 'de' ? 'de' : 'en-gb');

/**
 * The preferred target before the user starred one: the language opposite the UI language,
 * British English for a German UI and German for an English one.
 */
export function systemPreferredTarget(ui: UiLanguage): TranslatorLanguage {
  return ui === 'de' ? 'en-gb' : 'de';
}

/**
 * The target that replaces one in the same language as the source: the UI language, or, for a
 * text in the UI language itself, German for English and British English for anything else.
 */
export function alternativeTarget(collision: TranslatorLanguage, ui: UiLanguage = 'de'): TranslatorLanguage {
  const own = uiTarget(ui);
  if (!sameLanguage(own, collision)) return own;
  return baseLanguage(collision) === 'en' ? 'de' : 'en-gb';
}

/**
 * The target for a text in `source` (`null` while it is not known): the preferred target, or the
 * alternative when the text is already in that language.
 */
export function automaticTarget(
  source: TranslatorLanguage | null,
  preferred: TranslatorLanguage,
  ui: UiLanguage,
): TranslatorLanguage {
  return source && sameLanguage(source, preferred) ? alternativeTarget(source, ui) : preferred;
}

/** The stored preferred target: `system` follows the UI language (`systemPreferredTarget`). */
export type PreferredTargetChoice = TranslatorLanguage | 'system';

/** The preferred target a stored choice stands for. */
export function resolvePreferredTarget(choice: PreferredTargetChoice, ui: UiLanguage): TranslatorLanguage {
  return choice === 'system' ? systemPreferredTarget(ui) : choice;
}

/** How long a failed request's message shows before the output is empty again. */
export const TEXT_ERROR_MS = 5000;

/** A text over a limit of the request, found before anything is sent. */
export class TextLimitError extends Error {
  constructor(readonly limit: 'text' | 'sentences') {
    super(`translator ${limit} limit`);
  }
}

/**
 * What a failed request of the page says. A refusal the shared list covers (a model that could
 * not answer, a disabled translator, 403, 429, an unreachable service) shows that message; a
 * 400 shows the page's own.
 */
export function textErrorMessage(error: unknown, mode: TextMode, t: (key: string) => string): string {
  if (error instanceof TextLimitError) {
    return t(error.limit === 'text' ? 'translatorErrorTextTooLong' : 'translatorErrorTooManySentences');
  }
  return userErrorMessage(error, t, {
    fallbackKey: mode === 'rephrase' ? 'translatorErrorRephraseFailed' : 'translatorErrorTranslateFailed',
  });
}

/** Ctrl+Enter, or Cmd+Enter on Apple keyboards: translate without leaving the text field. */
export function isTranslateShortcut(event: { key: string; ctrlKey: boolean; metaKey: boolean }): boolean {
  return event.key === 'Enter' && (event.ctrlKey || event.metaKey);
}
