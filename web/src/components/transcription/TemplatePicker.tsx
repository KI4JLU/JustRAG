import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ArrowLeft, FileUser, Plus, Search, Trash2 } from 'lucide-react';
import {
  Badge,
  Button,
  IconAction,
  IconTile,
  Input,
  Item,
} from '@ki4jlu/design-system';
import { useModalContext } from '../../contexts/ModalContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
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
  const library = shown.filter((template) => template.builtIn);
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
      <h3 className="m-0 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">{title}</h3>
      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] gap-stack-md">{children}</div>
    </section>
  );

  const card = (template: Template) => {
    const active = template.id === selectedId;
    return (
      <Item key={template.id} variant={active ? 'selected' : 'outline'} className="min-w-0 flex-col items-stretch gap-stack-sm">
        <div className="flex min-w-0 items-center gap-3">
          <IconTile tone={active ? 'solid' : 'neutral'} size="md">
            <FileUser aria-hidden="true" />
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
            className="-ms-3"
            aria-label={t('transcriptionTemplateUseNamed').replace('{name}', template.name)}
            onClick={() => onUse(template.id)}
          >
            {t('transcriptionTemplateUse')}
          </Button>
          <Button
            type="button"
            variant="link"
            size="sm"
            aria-label={t('transcriptionTemplateAdaptNamed').replace('{name}', template.name)}
            onClick={() => onAdapt(template)}
          >
            {t('transcriptionTemplateAdapt')}
          </Button>
          {!template.builtIn && (
            <IconAction
              size="icon-sm"
              variant="ghost-destructive"
              className="ml-auto"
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
      <div className="flex items-center gap-2 border-b border-outline-variant px-4 py-3">
        <IconAction label={t('transcriptionTemplateBack')} onClick={onBack}>
          <ArrowLeft aria-hidden="true" className="size-4" />
        </IconAction>
        <h2 className="m-0 min-w-0 flex-1 truncate text-xs font-semibold uppercase tracking-wider text-on-surface">
          {t('transcriptionTemplateDialogTitle')}
        </h2>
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
      </div>
      {searching && (
        <div className="border-b border-outline-variant px-6 py-3">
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
        </div>
      )}
      <div className="flex max-h-[60vh] min-w-0 flex-1 flex-col gap-stack-lg overflow-y-auto overflow-x-hidden p-6">
        {group(
          t('transcriptionTemplateOwn'),
          <>
            {!filtering && (
              <Button
                type="button"
                variant="dashed"
                onClick={onNew}
                className="h-auto min-h-32 min-w-0 flex-col gap-1"
              >
                <Plus aria-hidden="true" className="size-5" />
                <span className="text-base font-semibold text-on-surface">{t('transcriptionTemplateNew')}</span>
                <span className="text-sm font-normal text-on-surface-variant">{t('transcriptionTemplateNewHint')}</span>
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
