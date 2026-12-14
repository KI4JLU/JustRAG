import { memo } from 'react';
import { Badge, type BadgeProps } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { fillTemplate } from '../../utils/sourceDisplay';
import { sourceMetaLabelKey, type SourceMetadata } from '../../utils/sourceMetadata';

interface SourceMetadataHeaderProps {
    meta: SourceMetadata;
    /** Asks about a category or keyword in the chat. Without it they are plain chips. */
    onKeyword?: (keyword: string) => void;
}

interface ChipProps {
    value: string;
    tone?: BadgeProps['tone'];
    /** A colour outside the tones (the category's violet). */
    color?: string;
    onAsk?: (value: string) => void;
}

// The category's chips: violet from the category palette, set apart from the keywords' primary.
const CATEGORY_COLOR = 'var(--color-category-8)';

/** One category or keyword: a clickable badge that asks about it, or a plain one. */
function Chip({ value, tone, color, onAsk }: ChipProps) {
    const { t } = useTheme();
    if (!onAsk) return <Badge tone={tone} color={color}>{value}</Badge>;
    const ask = fillTemplate(t('sourceKeywordAsk'), { keyword: value });
    return (
        <Badge asChild tone={tone} color={color}>
            <button type="button" title={ask} aria-label={ask} onClick={() => onAsk(value)}>
                {value}
            </button>
        </Badge>
    );
}

/**
 * A Git article's metadata (category, keywords, …) above the cited passage:
 * label/value rows, the category and keywords as chips. A chip asks the chat
 * about its value when `onKeyword` is given.
 */
function SourceMetadataHeaderComp({ meta, onKeyword }: SourceMetadataHeaderProps) {
    const { t } = useTheme();
    const label = (written: string) => {
        const key = sourceMetaLabelKey(written);
        return key ? t(key) : written;
    };
    return (
        <dl className="m-0 mb-3 grid grid-cols-[auto_1fr] items-baseline gap-x-3 gap-y-1.5 text-xs">
            {meta.fields.map((f, i) => (
                <div key={`${f.label}-${i}`} className="contents">
                    <dt className="text-on-surface-variant">{label(f.label)}</dt>
                    {f.chips ? (
                        <dd className="m-0 flex min-w-0 flex-wrap gap-1.5">
                            {f.chips.map(c => <Chip key={c} value={c} color={CATEGORY_COLOR} onAsk={onKeyword} />)}
                        </dd>
                    ) : (
                        <dd className="m-0 min-w-0 break-words text-on-surface">{f.value}</dd>
                    )}
                </div>
            ))}
            {meta.keywords.length > 0 && (
                <div className="contents">
                    <dt className="text-on-surface-variant">{label(meta.keywordLabel ?? 'Stichwörter')}</dt>
                    <dd className="m-0 flex min-w-0 flex-wrap gap-1.5">
                        {meta.keywords.map(kw => <Chip key={kw} value={kw} tone="primary" onAsk={onKeyword} />)}
                    </dd>
                </div>
            )}
        </dl>
    );
}

export const SourceMetadataHeader = memo(SourceMetadataHeaderComp);
