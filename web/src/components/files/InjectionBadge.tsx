import { ShieldAlert } from 'lucide-react';
import { Badge } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { InjectionDetail } from '../../types';

/**
 * The prompt-injection screen's flag on a library file or a chat attachment
 * (Atlas#246): advisory only, the file is read as usual. The snippet is
 * untrusted document text: it goes into the tooltip and accessible name as a
 * plain string, never as markup.
 */
export function InjectionBadge({ detail }: { detail?: InjectionDetail }) {
    const { t } = useTheme();
    const label = detail?.snippet ? `${t('fileInjectionFlagged')}: ${detail.snippet}` : t('fileInjectionFlagged');
    return (
        <Badge tone="warning" appearance="text" title={label} aria-label={label} className="shrink-0">
            <ShieldAlert aria-hidden="true" />
            {t('fileInjectionFlagged')}
        </Badge>
    );
}
