import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ArrowLeft, Plus, Search, Trash2 } from 'lucide-react';
import {
  Badge,
  Button,
  CardStrip,
  Eyebrow,
  IconAction,
  IconTile,
  Input,
  Item,
} from '@ki4jlu/design-system';
import { useModalContext } from '../../contexts/ModalContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { TemplateIcon } from './TemplateIcon';
import { matchingTemplates, templateSummary } from './templateStructure';
import type { Template } from './types';

export interface TemplatePickerProps {
  templates: readonly Template[];
  selectedId: string | null;
  /** Uses the template for the summary; the picker is left after it. */
  onUse: (id: string) => void;
  onDelete: (id: string) => Promise<boolean>;
  /** „Neue Vorlage“: the editor on an empty template. */
  onNew: () => void;
  /** „Anpassen“: the editor on this template (a built-in one as a copy of its own). */
  onAdapt: (template: Template) => void;
  /** Leaves the picker without a change. */
  onBack: () => void;
}

/**
 * „Vorlage wählen“, in the place of the export preview: the user's own templates (with the tile for
 * a new one) and the library of built-in ones, as cards with their sections; „Verwenden“ takes one
 * for the summary. Reached by „Ändern“ on the summary and left by the arrow.
 */
export function TemplatePicker({ templates, selectedId, onUse, onDelete, onNew, onAdapt, onBack }: TemplatePickerProps) {
  const { t } = useTheme();
  const { showConfirm } = useModalContext();
  const toast = useToast();
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState('');
  const searchField = useRef<HTMLInputElement>(null);
  // The field takes the focus when the search is opened by the user (not on first render).
  useEffect(() => {
    if (searching) searchField.current?.focus();
  }, [searching]);

  const shown = useMemo(() => matchingTemplates(templates, query), [templates, query]);
  const own = shown.filter((template) => !template.builtIn);
  // The Atlas proposal: the library by name (Fokusgruppe, Interview, Meeting-Protokoll, Standard-Protokoll).
  const library = shown.filter((template) => template.builtIn).sort((a, b) => a.name.localeCompare(b.name, 'de'));
  const filtering = query.trim() !== '';

  const remove = async (template: Template): Promise<void> => {
    const confirmed = await showConfirm(
      t('transcriptionTemplateDeleteConfirm').replace('{name}', template.name),
      t('transcriptionTemplateDeleteTitle'),
      { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
    );
    if (confirmed && !(await onDelete(template.id))) toast.error(t('transcriptionTemplateDeleteFailed'));
  };

  /** A group of cards under a small capital title, as the groups of the export list in ki-chat. */
  const group = (title: string, children: ReactNode) => (
    <section className="flex flex-col gap-stack-md">
      <Eyebrow asChild tone="muted">
        <h3>{title}</h3>
      </Eyebrow>
      {/* The Atlas proposal: two cards a row, one on a narrow screen. */}
      <div className="grid grid-cols-1 gap-stack-md sm:grid-cols-2">{children}</div>
    </section>
  );

  const card = (template: Template) => {
    const active = template.id === selectedId;
    return (
      // 120px, as „Neue Vorlage" beside it (the Atlas proposal): the actions keep their 32px to click but
      // reach over the row's edges, so the row is as high as their text.
      <Item key={template.id} variant={active ? 'selected' : 'outline'} className="min-h-30 min-w-0 flex-col items-stretch gap-stack-sm">
        <div className="flex min-w-0 items-center gap-3">
          {/* The Atlas proposal: a 28px tile on an 8px radius, the template's file with a person. */}
          <IconTile tone={active ? 'solid' : 'neutral'} size="sm" className="rounded-lg">
            <TemplateIcon />
          </IconTile>
          <span className="min-w-0 flex-1 truncate font-semibold text-on-surface">{template.name}</span>
          {active && <Badge tone="primary" className="shrink-0">{t('transcriptionTemplateActive')}</Badge>}
        </div>
        <p className="m-0 min-w-0 break-words text-sm text-on-surface-variant">{templateSummary(template)}</p>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="link"
            size="sm"
            // The link button's own inset is taken back, so „Verwenden“ stands under the title.
            className="-my-1.5 -ms-3"
            aria-label={t('transcriptionTemplateUseNamed').replace('{name}', template.name)}
            onClick={() => onUse(template.id)}
          >
            {t('transcriptionTemplateUse')}
          </Button>
          <Button
            type="button"
            variant="link"
            size="sm"
            className="-my-1.5"
            aria-label={t('transcriptionTemplateAdaptNamed').replace('{name}', template.name)}
            onClick={() => onAdapt(template)}
          >
            {t('transcriptionTemplateAdapt')}
          </Button>
          {!template.builtIn && (
            <IconAction
              size="icon-sm"
              variant="ghost-destructive"
              className="-my-1.5 ml-auto"
              label={t('transcriptionTemplateDelete').replace('{name}', template.name)}
              onClick={() => void remove(template)}
            >
              <Trash2 aria-hidden="true" className="size-4" />
            </IconAction>
          )}
        </div>
      </Item>
    );
  };

  return (
    <>
      {/* 53px, as the preview's title strip in its place (32px controls, 10px above and below, the rule). */}
      <CardStrip className="flex items-center gap-2 py-2.5">
        <IconAction label={t('transcriptionTemplateBack')} onClick={onBack}>
          <ArrowLeft aria-hidden="true" className="size-4" />
        </IconAction>
        <Eyebrow asChild>
          <h2 className="min-w-0 flex-1 truncate">{t('transcriptionTemplateDialogTitle')}</h2>
        </Eyebrow>
        <IconAction
          label={t('transcriptionTemplateSearch')}
          aria-pressed={searching}
          onClick={() => {
            setSearching((on) => !on);
            if (searching) setQuery('');
          }}
        >
          <Search aria-hidden="true" className="size-4" />
        </IconAction>
      </CardStrip>
      {searching && (
        <CardStrip size="sm">
          <Input
            ref={searchField}
            type="search"
            leadingIcon={<Search aria-hidden="true" />}
            placeholder={t('transcriptionTemplateSearch')}
            aria-label={t('transcriptionTemplateSearch')}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Escape') {
                setQuery('');
                setSearching(false);
              }
            }}
          />
        </CardStrip>
      )}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-stack-lg overflow-y-auto overflow-x-hidden p-6">
        {group(
          t('transcriptionTemplateOwn'),
          <>
            {!filtering && (
              <Button
                type="button"
                variant="dashed"
                onClick={onNew}
                className="h-auto min-h-30 min-w-0 flex-col gap-1"
              >
                <Plus aria-hidden="true" className="size-5.5" />
                <span className="text-base font-semibold text-on-surface">{t('transcriptionTemplateNew')}</span>
                <span className="text-xs font-normal text-on-surface-variant">{t('transcriptionTemplateNewHint')}</span>
              </Button>
            )}
            {own.map(card)}
          </>,
        )}
        {library.length > 0 && group(t('transcriptionTemplateLibrary'), library.map(card))}
        {filtering && shown.length === 0 && (
          <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionTemplateNoMatch')}</p>
        )}
      </div>
    </>
  );
}
