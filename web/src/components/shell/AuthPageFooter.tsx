import { Button } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { LanguageFlag } from '../ui/LanguageFlag';

/** What sits under the card of a signed-out page: the language toggle. */
export function AuthPageFooter() {
    const { language, setLanguage } = useTheme();
    const otherLanguage = language === 'de' ? 'en' : 'de';
    /* The toggle shows where it leads: flag and name of the other language.
     * That name is the accessible name too, and `lang` has a screen reader say
     * it in its own language — an `aria-label` would override the text and be
     * read in the page's language. */
    return (
        <Button
            variant="outline"
            size="sm"
            type="button"
            onClick={() => setLanguage(otherLanguage)}
            lang={otherLanguage}
        >
            <LanguageFlag language={otherLanguage} />
            {otherLanguage === 'de' ? 'Deutsch' : 'English'}
        </Button>
    );
}
