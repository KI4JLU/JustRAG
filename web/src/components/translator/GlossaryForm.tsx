import { memo, useCallback, useDeferredValue, useEffect, useId, useMemo, useState } from 'react';
import { Loader2, Plus, Search, Trash2 } from 'lucide-react';
import { Button, cn, DialogBody, DialogFooter, fieldVariants, IconAction, Input, Label, PanelSection, Textarea } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { userErrorMessage } from '../../utils/userErrors';
import { createGlossary, updateGlossary } from './api';
import { GLOSSARY_LIMITS } from './glossaryLimits';
import type { GlossaryDetail, GlossaryEntry, GlossaryLanguage } from './types';

/** A pair of terms; a language the user did not choose (`null`) follows the languages on offer. */
interface TermRow {
  key: string;
  sourceLanguage: GlossaryLanguage | null;
  sourceTerm: string;
  targetLanguage: GlossaryLanguage | null;
  targetTerm: string;
}

/** Pairs mounted at once, then this many more per turn: hundreds of selects at once block the dialog for seconds. */
const FIRST_ROWS = 30;
const MORE_ROWS = 40;
/** The search field is there from this many pairs on: a short glossary is read at a glance. */
const SEARCH_FROM = 8;

const newRow = (): TermRow => ({
  key: crypto.randomUUID(),
  sourceLanguage: null,
  sourceTerm: '',
  targetLanguage: null,
  targetTerm: '',
});

/** The language of a term: the one chosen, else the preferred one when on offer, else the first. */
const termLanguage = (
  chosen: GlossaryLanguage | null,
  languages: readonly GlossaryLanguage[],
  preferred: GlossaryLanguage,
): GlossaryLanguage | undefined => chosen ?? (languages.includes(preferred) ? preferred : languages[0]);

interface GlossaryFormProps {
  /** The glossary being edited; `null` for a new one. */
  glossary: GlossaryDetail | null;
  /** The languages a term can be in. */
  languages: readonly GlossaryLanguage[];
  /** The caller may read the entries only (the viewer): nothing can be changed or saved. */
  readOnly?: boolean;
  /** Back to the list. */
  onDone: () => void;
  /** A glossary was made or changed; the list is read again. */
  onSaved: () => void;
}

/**
 * A new glossary, or one being edited: name, description, category and its term pairs. Whoever
 * may only read it (the viewer) sees the same, locked.
 */
export function GlossaryForm({ glossary, languages, readOnly = false, onDone, onSaved }: GlossaryFormProps) {
  const { t } = useTheme();
  const toast = useToast();
  const id = useId();
  const [name, setName] = useState(glossary?.name ?? '');
  const [description, setDescription] = useState(glossary?.description ?? '');
  const [category, setCategory] = useState(glossary?.category ?? '');
  const [rows, setRows] = useState<TermRow[]>(() =>
    glossary && glossary.entries.length > 0
      ? glossary.entries.map((entry) => ({ key: crypto.randomUUID(), ...entry }))
      : [newRow()],
  );
  // A long glossary fills in over a few turns of the event loop, the first pairs at once.
  const [shown, setShown] = useState(FIRST_ROWS);

  // The pairs shown: all of them, or those with the search text in a term (any case). The query
  // is deferred, so typing in the field is not held up by filtering hundreds of pairs.
  const [query, setQuery] = useState('');
  const needle = useDeferredValue(query).trim().toLowerCase();
  // The pairs edited since the search began stay in the list: a pair whose term no longer holds the
  // search text would vanish under the cursor while it is being rewritten, and an unfinished pair
  // is dropped on save.
  const [edited, setEdited] = useState<ReadonlySet<string>>(() => new Set());
  const matches = useMemo(
    () =>
      needle
        ? rows.flatMap((row, position) =>
            // A pair with nothing in it yet (the one just added) stays too: it is being filled in.
            edited.has(row.key) ||
            (!row.sourceTerm && !row.targetTerm) ||
            row.sourceTerm.toLowerCase().includes(needle) ||
            row.targetTerm.toLowerCase().includes(needle)
              ? [position]
              : [],
          )
        : null,
    [rows, needle, edited],
  );
  // A new search starts with the first pairs again, not with all that were filled in before, and
  // with no pair kept from the one before.
  const [searched, setSearched] = useState(needle);
  if (searched !== needle) {
    setSearched(needle);
    setShown(FIRST_ROWS);
    setEdited((current) => (current.size === 0 ? current : new Set()));
  }
  const listed = matches ? matches.length : rows.length;
  useEffect(() => {
    if (shown >= listed) return;
    const timer = setTimeout(() => setShown((count) => count + MORE_ROWS), 0);
    return () => clearTimeout(timer);
  }, [shown, listed]);
  const [problem, setProblem] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Stable, so a keystroke in one pair redoes that pair only: a glossary has hundreds of them.
  const patchRow = useCallback((key: string, patch: Partial<TermRow>): void => {
    setRows((current) => current.map((row) => (row.key === key ? { ...row, ...patch } : row)));
    setEdited((current) => (current.has(key) ? current : new Set(current).add(key)));
  }, []);
  const removeRow = useCallback(
    (key: string): void =>
      // The last pair is emptied, not removed: there is always one to fill in.
      setRows((current) =>
        current.length > 1
          ? current.filter((other) => other.key !== key)
          : current.map((row) => (row.key === key ? { ...row, sourceTerm: '', targetTerm: '' } : row)),
      ),
    [],
  );

  // `position` is the pair's place in the whole glossary, so a pair keeps its number while a search hides the others.
  const renderRow = (row: TermRow, position: number) => (
    <TermRowFields
      key={row.key}
      row={row}
      index={position}
      languages={languages}
      readOnly={readOnly}
      onPatch={patchRow}
      onRemove={removeRow}
    />
  );

  const submit = async (): Promise<void> => {
    if (saving || readOnly) return;
    const entries: GlossaryEntry[] = [];
    for (const row of rows) {
      const hasSource = row.sourceTerm.trim() !== '';
      const hasTarget = row.targetTerm.trim() !== '';
      // A pair with only one side would be dropped from the replacement without a word.
      if (hasSource !== hasTarget) return setProblem(t('translatorGlossaryTermIncomplete'));
      if (!hasSource) continue;
      const sourceLanguage = termLanguage(row.sourceLanguage, languages, 'de');
      const targetLanguage = termLanguage(row.targetLanguage, languages, 'en');
      // No language on offer (the list is not read): nothing can be saved.
      if (!sourceLanguage || !targetLanguage) return setProblem(t('translatorGlossarySaveFailed'));
      entries.push({ sourceLanguage, sourceTerm: row.sourceTerm.trim(), targetLanguage, targetTerm: row.targetTerm.trim() });
    }
    if (!name.trim()) return setProblem(t('translatorGlossaryNameRequired'));
    if (entries.length === 0) return setProblem(t('translatorGlossaryTermRequired'));
    setProblem(null);
    setSaving(true);
    try {
      const input = { name: name.trim(), description: description.trim(), category: category.trim(), entries };
      if (glossary) await updateGlossary(glossary.id, input);
      else await createGlossary({ ...input, visibility: 'private' });
      toast.success(t(glossary ? 'translatorGlossaryUpdated' : 'translatorGlossaryCreated'));
      onSaved();
      onDone();
    } catch (err: unknown) {
      setProblem(userErrorMessage(err, t, { fallbackKey: 'translatorGlossarySaveFailed' }));
    } finally {
      setSaving(false);
    }
  };

  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
      className="flex min-h-0 flex-col gap-stack-md"
    >
      <DialogBody className="grid content-start gap-stack-md">
      <div className="flex flex-col gap-1">
        <Label htmlFor={`${id}-name`}>{t('translatorGlossaryNameLabel')}</Label>
        <Input
          id={`${id}-name`}
          value={name}
          readOnly={readOnly}
          maxLength={GLOSSARY_LIMITS.nameMax}
          placeholder={t('translatorGlossaryNamePlaceholder')}
          onChange={(event) => setName(event.target.value)}
        />
      </div>
      <div className="flex flex-col gap-1">
        <Label htmlFor={`${id}-description`}>{t('translatorGlossaryDescriptionLabel')}</Label>
        <Textarea
          id={`${id}-description`}
          value={description}
          readOnly={readOnly}
          placeholder={t('translatorGlossaryDescriptionPlaceholder')}
          maxLength={GLOSSARY_LIMITS.descriptionMax}
          onChange={(event) => setDescription(event.target.value)}
          className="min-h-20"
        />
      </div>
      <div className="flex flex-col gap-1">
        <Label htmlFor={`${id}-category`}>{t('translatorGlossaryCategory')}</Label>
        <Input
          id={`${id}-category`}
          value={category}
          readOnly={readOnly}
          maxLength={GLOSSARY_LIMITS.categoryMax}
          placeholder={t('translatorGlossaryCategoryPlaceholder')}
          onChange={(event) => setCategory(event.target.value)}
        />
      </div>
      {/* A group named by its title and described by its hint, as a fieldset would be. */}
      <PanelSection
        role="group"
        title={t('translatorGlossaryTermsLabel')}
        hint={<span id={`${id}-terms-hint`}>{t('translatorGlossaryCaseHint')}</span>}
        aria-describedby={`${id}-terms-hint`}
      >
        {rows.length >= SEARCH_FROM || query ? (
          <div className="flex flex-col gap-1">
            <Input
              type="search"
              leadingIcon={<Search aria-hidden="true" />}
              aria-label={t('translatorGlossarySearchLabel')}
              placeholder={t('translatorGlossarySearchPlaceholder')}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              // Enter here finds, it does not save the glossary.
              onKeyDown={(event) => {
                if (event.key === 'Enter') event.preventDefault();
              }}
            />
            {needle ? (
              <p role="status" className="m-0 text-sm text-on-surface-variant">
                {listed === 0
                  ? t('translatorGlossarySearchNone')
                  : t('translatorGlossarySearchCount')
                      .replace('{shown}', String(listed))
                      .replace('{total}', String(rows.length))}
              </p>
            ) : null}
          </div>
        ) : null}
        {matches
          ? matches.slice(0, shown).map((position) => renderRow(rows[position]!, position))
          : rows.slice(0, shown).map((row, position) => renderRow(row, position))}
        {readOnly ? null : (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setRows((current) => [...current, newRow()]);
              // The new pair is the last one: a search would hide it, so it ends.
              setQuery('');
              setShown(rows.length + 1);
            }}
            className="self-start"
          >
            <Plus aria-hidden="true" className="size-4" />
            {t('translatorGlossaryAddPair')}
          </Button>
        )}
      </PanelSection>
      </DialogBody>
      {problem ? (
        <p role="alert" className="m-0 text-sm text-error">
          {problem}
        </p>
      ) : null}
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          {t('translatorBack')}
        </Button>
        {readOnly ? null : (
          <Button type="submit" disabled={saving}>
            {saving ? <Loader2 aria-hidden="true" className="size-4 animate-spin" /> : null}
            {t(glossary ? 'translatorGlossaryUpdate' : 'translatorGlossaryCreate')}
          </Button>
        )}
      </DialogFooter>
    </form>
  );
}

interface TermRowFieldsProps {
  row: TermRow;
  index: number;
  languages: readonly GlossaryLanguage[];
  readOnly: boolean;
  onPatch: (key: string, patch: Partial<TermRow>) => void;
  onRemove: (key: string) => void;
}

/**
 * One pair of terms. Memoised: `patchRow` keeps the objects of the pairs it did not touch, so
 * typing in one of hundreds of rows does not redo the others. A row below the fold is not laid
 * out or painted until it is near (`content-visibility`).
 */
const TermRowFields = memo(function TermRowFields({ row, index, languages, readOnly, onPatch, onRemove }: TermRowFieldsProps) {
  const { t } = useTheme();
  const number = String(index + 1);
  return (
    <div className="flex flex-wrap items-center gap-2 [contain-intrinsic-size:auto_2.5rem] [content-visibility:auto] sm:flex-nowrap">
      <TermLanguage
        label={t('translatorGlossarySourceLanguageOf').replace('{number}', number)}
        options={languages}
        value={termLanguage(row.sourceLanguage, languages, 'de')}
        disabled={readOnly}
        onChange={(sourceLanguage) => onPatch(row.key, { sourceLanguage })}
      />
      <Input
        aria-label={t('translatorGlossarySourceTermOf').replace('{number}', number)}
        value={row.sourceTerm}
        readOnly={readOnly}
        placeholder={t('translatorGlossarySourceTerm')}
        onChange={(event) => onPatch(row.key, { sourceTerm: event.target.value })}
        className="min-w-0 flex-1"
      />
      <span aria-hidden="true">→</span>
      <TermLanguage
        label={t('translatorGlossaryTargetLanguageOf').replace('{number}', number)}
        options={languages}
        value={termLanguage(row.targetLanguage, languages, 'en')}
        disabled={readOnly}
        onChange={(targetLanguage) => onPatch(row.key, { targetLanguage })}
      />
      <Input
        aria-label={t('translatorGlossaryTargetTermOf').replace('{number}', number)}
        value={row.targetTerm}
        readOnly={readOnly}
        placeholder={t('translatorGlossaryTargetTerm')}
        onChange={(event) => onPatch(row.key, { targetTerm: event.target.value })}
        className="min-w-0 flex-1"
      />
      {readOnly ? null : (
        <IconAction label={t('translatorGlossaryRemovePair')} onClick={() => onRemove(row.key)}>
          <Trash2 aria-hidden="true" className="size-4" />
        </IconAction>
      )}
    </div>
  );
});

/**
 * The language of a term, as its code (DE, EN). A plain `select`: a glossary has hundreds of pairs
 * and the DS `Select` costs milliseconds each to mount (about two seconds for 800 of them).
 */
function TermLanguage({
  label,
  options,
  value,
  disabled,
  onChange,
}: {
  label: string;
  options: readonly GlossaryLanguage[];
  value: GlossaryLanguage | undefined;
  disabled?: boolean;
  onChange: (language: GlossaryLanguage) => void;
}) {
  return (
    <select
      aria-label={label}
      value={value ?? ''}
      disabled={disabled}
      onChange={(event) => {
        const language = options.find((option) => option === event.target.value);
        if (language) onChange(language);
      }}
      className={cn(fieldVariants(), 'w-20 shrink-0 px-3')}
    >
      {options.map((language) => (
        <option key={language} value={language}>
          {language.toUpperCase()}
        </option>
      ))}
    </select>
  );
}
