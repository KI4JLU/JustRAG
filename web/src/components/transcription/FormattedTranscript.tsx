import { ColorSwatch } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { SpeakerBlock } from './blocks';
import type { FormattedBlock, TranscriptFormat } from './transcriptFormat';

/**
 * The full transcript as its format lays it out (the Atlas proposal, ki-chat's „Verlauf“ preview): a
 * block per statement — or per speaker, grouped —, with a dot in the speaker's colour, the name and the
 * time over the text as the format says; framed as a speech bubble, or with a rule below it.
 */
export function FormattedTranscript({
  blocks,
  format,
  colorOf,
}: {
  blocks: readonly FormattedBlock[];
  format: TranscriptFormat;
  /** The speaker's colour, as a CSS colour (`speakerColor`). */
  colorOf: (block: SpeakerBlock) => string;
}) {
  const { t } = useTheme();
  if (blocks.length === 0) {
    return <p className="m-0 py-10 text-center text-sm text-on-surface-variant">{t('transcriptionFormatAllHidden')}</p>;
  }
  return (
    <ol aria-label={t('transcriptionExportFull')} className="m-0 flex list-none flex-col gap-3 p-0">
      {blocks.map((block) => {
        const avatar = format.avatars;
        const head = avatar || block.name || block.time;
        return (
          <li
            key={block.key}
            className={
              format.bubbles
                ? 'flex flex-col gap-2 rounded-xl border border-outline-variant bg-surface p-4'
                : 'flex flex-col gap-2 border-b border-outline-variant pb-3'
            }
          >
            {head ? (
              <div className="flex items-center gap-2.5">
                {avatar ? <ColorSwatch aria-hidden="true" color={colorOf(block.source)} className="size-8" /> : null}
                {block.name ? <span className="text-sm font-semibold text-on-surface">{block.name}</span> : null}
                {block.time ? <span className="text-xs text-on-surface-variant">[{block.time}]</span> : null}
              </div>
            ) : null}
            {block.lines.map((line, index) => (
              <p key={index} className="m-0 text-[15px] leading-6 whitespace-pre-line text-on-surface">
                {line.time ? <span className="me-2 text-xs text-on-surface-variant">[{line.time}]</span> : null}
                {line.text}
              </p>
            ))}
          </li>
        );
      })}
    </ol>
  );
}
