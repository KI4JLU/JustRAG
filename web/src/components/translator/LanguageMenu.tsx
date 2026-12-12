import { ChevronDown, Star } from 'lucide-react';
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  cn,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { languageOptions, type PreferredTargetChoice, type SourceLanguage } from './languages';
import type { TranslatorLanguage } from './types';

type LanguageMenuProps = {
  /** Names the menu for screenreaders, e.g. "Ausgangssprache". */
  label: string;
  disabled?: boolean;
  className?: string;
} & (
  | {
      /** Offers "Automatisch" first. */
      allowAuto: true;
      value: SourceLanguage;
      onChange: (language: SourceLanguage) => void;
    }
  | {
      allowAuto?: false;
      value: TranslatorLanguage;
      onChange: (language: TranslatorLanguage) => void;
      /**
       * The preferred target: each language can be starred. `choice` is what the user starred
       * (`system`: nothing, then `preferred` is the default); starring the starred one again
       * goes back to the default.
       */
      preference?: {
        choice: PreferredTargetChoice;
        preferred: TranslatorLanguage;
        onChange: (choice: PreferredTargetChoice) => void;
      };
    }
);

/**
 * A language of the translator's bar: its name with a chevron, opening the fixed list of
 * languages (no search). The chosen one is marked. The list is a menu of radio items, so the
 * arrow keys, type-ahead, Enter and Escape work as in any menu.
 */
export function LanguageMenu(props: LanguageMenuProps) {
  const { t } = useTheme();
  const options = languageOptions(t);
  const name =
    props.value === 'auto'
      ? t('translatorDetectLanguage')
      : (options.find((option) => option.code === props.value)?.name ?? props.value);
  const items: Array<{ code: SourceLanguage; name: string }> = props.allowAuto
    ? [{ code: 'auto', name: t('translatorDetectLanguage') }, ...options]
    : options;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild disabled={props.disabled}>
        <Button type="button" variant="ghost" aria-label={`${props.label}: ${name}`} className={props.className}>
          {/* A picker's label cannot become an icon: a long language name is cut off in a narrow
              card rather than pushing the bar out of it. */}
          <span className="truncate">{name}</span>
          <ChevronDown aria-hidden="true" className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent aria-label={props.label} className="max-h-96 overflow-y-auto">
        <DropdownMenuRadioGroup
          value={props.value}
          onValueChange={(code) => {
            if (props.allowAuto) props.onChange(code as SourceLanguage);
            else if (code !== 'auto') props.onChange(code as TranslatorLanguage);
          }}
        >
          {items.map((item) => {
            const preference = props.allowAuto || item.code === 'auto' ? undefined : props.preference;
            if (!preference) {
              return (
                <DropdownMenuRadioItem key={item.code} value={item.code}>
                  {item.name}
                </DropdownMenuRadioItem>
              );
            }
            const code = item.code as TranslatorLanguage;
            const starred = preference.preferred === code;
            const explicit = starred && preference.choice === code;
            // Starring another language makes it the preferred one; the starred one again goes back
            // to the default, which the UI language decides.
            const toggle = (): void => {
              if (explicit) preference.onChange('system');
              else if (!starred) preference.onChange(code);
            };
            const starLabel = explicit
              ? t('translatorUnstarTarget')
              : starred
                ? t('translatorStarredDefaultTarget')
                : t('translatorStarTarget');
            return (
              <DropdownMenuRadioItem
                key={item.code}
                value={item.code}
                className="group"
                aria-keyshortcuts="Shift+Enter"
                aria-description={starred ? t('translatorPreferredTarget') : undefined}
                onKeyDown={(event) => {
                  if (event.key !== 'Enter' || !event.shiftKey) return;
                  // Shift+Enter stars the language instead of choosing it.
                  event.preventDefault();
                  toggle();
                }}
              >
                <span className="min-w-0 flex-1 truncate">{item.name}</span>
                {/* eslint-disable-next-line design-system/no-raw-ui-elements -- a star inside a menu
                    row: the DS Button's smallest icon size (32px) would make every row taller, and
                    the row, not the star, is what the keyboard reaches (Shift+Enter). */}
                <button
                  type="button"
                  tabIndex={-1}
                  aria-label={`${starLabel}: ${item.name}`}
                  aria-pressed={starred}
                  title={starLabel}
                  className={cn(
                    'ml-auto inline-flex shrink-0 items-center rounded-sm p-0.5 text-on-surface-variant hover:text-on-surface',
                    !starred && 'opacity-0 group-hover:opacity-100 group-data-[highlighted]:opacity-100 focus-visible:opacity-100',
                  )}
                  onClick={(event) => {
                    // The star never chooses the row: the menu stays open on the same target.
                    event.preventDefault();
                    event.stopPropagation();
                    toggle();
                  }}
                >
                  <Star aria-hidden="true" className="size-4" fill={starred ? 'currentColor' : 'none'} />
                </button>
              </DropdownMenuRadioItem>
            );
          })}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
