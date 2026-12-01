import { useRouter } from '@tanstack/react-router';
import { Button } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAppNavigate } from '../../routing/navigation';
import { LanguageFlag } from '../ui/LanguageFlag';
import { Footer } from './Footer';

interface AuthPageFooterProps {
    /**
     * Open the legal pages in a new tab instead of this one: for a page whose state a
     * navigation would lose (the password setup page has taken its link out of the URL).
     */
    legalInNewTab?: boolean;
}

const LEGAL_PATHS = { terms: '/terms', privacy: '/privacy', accessibility: '/accessibility' } as const;

/**
 * What sits under the card of a signed-out page (the login, the password
 * setup page): the language toggle and the legal links.
 */
export function AuthPageFooter({ legalInNewTab = false }: AuthPageFooterProps) {
    const { language, setLanguage } = useTheme();
    const navigateTo = useAppNavigate();
    const router = useRouter();
    const openLegal = (page: keyof typeof LEGAL_PATHS) => {
        if (legalInNewTab) window.open(router.buildLocation({ to: LEGAL_PATHS[page] }).href, '_blank', 'noopener');
        else navigateTo({ view: page });
    };
    const otherLanguage = language === 'de' ? 'en' : 'de';
    return (
        <>
            {/* The toggle shows where it leads: flag and name of the other
              * language. That name is the accessible name too, and `lang` has
              * a screen reader say it in its own language — an `aria-label`
              * would override the text and be read in the page's language. */}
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
            <Footer onNavigate={openLegal} />
        </>
    );
}
