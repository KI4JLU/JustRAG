import { STORAGE_NAMESPACE, useSharedStoredChoice } from '../../hooks/useStoredFlag';
import { resolvePreferredTarget, type PreferredTargetChoice, type UiLanguage } from './languages';
import { TRANSLATOR_LANGUAGES, type TranslatorLanguage } from './types';

const CHOICES: readonly PreferredTargetChoice[] = ['system', ...TRANSLATOR_LANGUAGES];

/**
 * User setting: the target language a translation goes into, starred in the target menu and
 * remembered in this browser. `system` (nothing starred) is the language opposite the UI language.
 */
export function usePreferredTarget(ui: UiLanguage): {
  choice: PreferredTargetChoice;
  preferred: TranslatorLanguage;
  setChoice: (choice: PreferredTargetChoice) => void;
} {
  const [choice, setChoice] = useSharedStoredChoice<PreferredTargetChoice>(
    `${STORAGE_NAMESPACE}translator.preferredTarget`,
    CHOICES,
    'system',
  );
  return { choice, preferred: resolvePreferredTarget(choice, ui), setChoice };
}
