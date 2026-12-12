import { memo } from 'react';
import { Badge, badgeVariants, cn } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { fillTemplate } from '../../utils/sourceDisplay';
import { SOURCE_META_LABEL_KEY, type SourceMetadata } from '../../utils/sourceMetadata';

interface SourceMetadataHeaderProps {
    meta: SourceMetadata;
    /** Asks about a keyword in the chat. Without it the keywords are plain chips. */
    onKeyword?: (keyword: string) => void;
}

/**
 * A Git article's metadata (category, keywords, …) above the cited passage:
 * label/value rows, the keywords as chips. A chip asks the chat about its
 * keyword when `onKeyword` is given.
 */
function SourceMetadataHeaderComp({ meta, onKeyword }: SourceMetadataHeaderProps) {
    const { t } = useTheme();
    const label = (written: string) => {
        const key = SOURCE_META_LABEL_KEY[written];
        return key ? t(key) : written;
    };
    return (
        <dl className="m-0 mb-3 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs">
            {meta.fields.map((f, i) => (
                <div key={`${f.label}-${i}`} className="contents">
                    <dt className="text-on-surface-variant">{label(f.label)}</dt>
                    <dd className="m-0 min-w-0 break-words text-on-surface">{f.value}</dd>
                </div>
            ))}
            {meta.keywords.length > 0 && (
                <div className="contents">
                    <dt className="text-on-surface-variant">{label(meta.keywordLabel ?? 'Stichwörter')}</dt>
                    <dd className="m-0 flex min-w-0 flex-wrap gap-1.5">
                        {meta.keywords.map(kw => (onKeyword ? (
                            // eslint-disable-next-line design-system/no-raw-ui-elements -- the DS has no clickable badge yet; styled with its own badgeVariants
                            <button
                                key={kw}
                                type="button"
                                className={cn(
                                    badgeVariants({ tone: 'primary' }),
                                    'cursor-pointer hover:bg-primary/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary',
                                )}
                                title={fillTemplate(t('sourceKeywordAsk'), { keyword: kw })}
                                aria-label={fillTemplate(t('sourceKeywordAsk'), { keyword: kw })}
                                onClick={() => onKeyword(kw)}
                            >
                                {kw}
                            </button>
                        ) : (
                            <Badge key={kw} tone="primary">{kw}</Badge>
                        )))}
                    </dd>
                </div>
            )}
        </dl>
    );
}

export const SourceMetadataHeader = memo(SourceMetadataHeaderComp);
