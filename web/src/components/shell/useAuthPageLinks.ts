import { useRouter } from '@tanstack/react-router';
import type { AuthLayoutLink } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAppNavigate } from '../../routing/navigation';
import { LEGAL_PATHS, isPlainClick, type LegalPageType } from '../../routing/legal';

/**
 * The legal links at the bottom of a signed-out page (the login, the password
 * setup page), for `AuthLayout`'s `links`: the imprint (external, new tab),
 * then the terms, privacy and accessibility pages. The DS draws and wraps the row.
 *
 * Every entry is a real link (`href`): a modified click opens a new tab and
 * the browser offers „Copy link"; a plain click goes through the router.
 *
 * `legalInNewTab`: open the legal pages in a new tab instead of this one — for
 * a page whose state a navigation would lose (the password setup page has
 * taken its link out of the URL).
 */
export function useAuthPageLinks(legalInNewTab = false): AuthLayoutLink[] {
    const { t } = useTheme();
    const navigateTo = useAppNavigate();
    const router = useRouter();
    const legal = (page: LegalPageType, label: string): AuthLayoutLink => ({
        label,
        href: router.buildLocation({ to: LEGAL_PATHS[page] }).href,
        ...(legalInNewTab ? { newTab: true } : {
            onClick: (e) => {
                if (!isPlainClick(e)) return;
                e.preventDefault();
                navigateTo({ view: page });
            },
        }),
    });
    return [
        { label: t('imprint'), href: t('imprintUrl'), newTab: true },
        legal('terms', t('termsOfUse')),
        legal('privacy', t('privacyPolicy')),
        legal('accessibility', t('accessibility')),
    ];
}
