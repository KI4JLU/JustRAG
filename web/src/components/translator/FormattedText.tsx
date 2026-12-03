import { memo, type ComponentProps } from 'react';
import { Markdown, SplitBoardContent, type MarkdownChange } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

interface FormattedTextProps extends Omit<ComponentProps<typeof SplitBoardContent>, 'children'> {
  /** The markdown. */
  text: string;
  /** Show what changed from an earlier text instead of `text`, still formatted. */
  changes?: readonly MarkdownChange[];
  /** Text size, in step with the board's. */
  small: boolean;
  /** The language of the text, for pronunciation and hyphenation. */
  language?: string;
}

/**
 * A text of the board shown as formatted markdown, read-only, in the place of its plain field.
 * Both panes use it, so the source and the result look alike. The words the renderer adds itself
 * (copy a code block, the state of a task) are the page's. Memoised: parsing a long text is the
 * costly part, and the board around it re-renders with every keystroke in the other pane.
 */
export const FormattedText = memo(function FormattedText({ text, changes, small, language, ...region }: FormattedTextProps) {
  const { t } = useTheme();
  return (
    <SplitBoardContent lang={language} dir="auto" {...region}>
      <Markdown
        changes={changes}
        size={small ? 'default' : 'lg'}
        labels={{
          copyCode: t('translatorCopy'),
          copiedCode: t('translatorCopied'),
          taskDone: t('translatorTaskDone'),
          taskOpen: t('translatorTaskOpen'),
          inserted: t('translatorDiffInserted'),
          deleted: t('translatorDiffDeleted'),
        }}
      >
        {text}
      </Markdown>
    </SplitBoardContent>
  );
});
