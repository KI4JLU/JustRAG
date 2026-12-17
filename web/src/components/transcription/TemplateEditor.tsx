import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { ArrowLeft, Check, ChevronDown, ChevronUp, FlaskConical, PenLine, RefreshCw, Trash2 } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Button,
  Card,
  CardStrip,
  Eyebrow,
  IconAction,
  Input,
  Label,
  Markdown,
  Select,
  Skeleton,
  Sortable,
  SortableGroup,
  SortableItem,
  SortableItemHandle,
  SortableOverlay,
  Separator,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Spinner,
  Textarea,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import {
  PLACEHOLDERS,
  toStructure,
  TEMPLATE_NAME_MAX,
  TEMPLATE_TEXT_MAX,
  blockKey,
  draftProblem,
  insertToken,
  moveBlock,
  placeholderToken,
  removeBlock,
  updateBlock,
  type DraftProblem,
  type EditorBlock,
  type Placeholder,
  type TemplateDraft,
} from './templateDraft';
import { blockMarkdown, fillPlaceholders, type PlaceholderValues } from './templateStructure';
import type { TemplateBlock } from './types';

const ICON = { 'aria-hidden': true, className: 'size-4' } as const;

/** What „Vorschau testen" wrote for a section, and the instruction it was written for. */
interface Written {
  text: string;
  instruction: string;
}

/** How long a palette button says „Eingefügt“ after its use. */
const INSERTED_MS = 1200;

/** The AI sections the palette offers with a heading and an instruction of their own. */
const SHORTCUTS = ['summary', 'todos', 'decisions', 'results', 'keyPoints', 'quotes', 'topics'] as const;
type Shortcut = (typeof SHORTCUTS)[number];

/** The field of a block that last had the focus, so a placeholder goes there. */
interface FocusedField {
  key: string;
  field: 'text' | 'heading' | 'instruction';
  element: HTMLInputElement | HTMLTextAreaElement;
}

export interface TemplateEditorProps {
  draft: TemplateDraft;
  /** What the placeholders stand for in the preview: the open transcript's facts. */
  values: PlaceholderValues;
  /** Saves it; `false` when the server would not. */
  onSave: (draft: TemplateDraft) => Promise<boolean>;
  /** Leaves the editor without saving. */
  onBack: () => void;
  /**
   * „Vorschau testen": what the model writes for each AI section, in order; `null` while the server
   * cannot (the button is then off and says so).
   */
  onPreview?: ((structure: TemplateBlock[]) => Promise<string[]>) | null;
}

/**
 * The template editor: the name, the palette (the transcript's facts, fixed text, sections the
 * model writes), the blocks in order (moved with arrows, deleted) and, beside them, the template as
 * it will look with the facts filled in. „Vorschau testen" fills each AI section with what the model
 * writes from an excerpt (`onPreview`); while the server cannot, a section shows what it is told to
 * write. Saving makes the template the one in use.
 */
export function TemplateEditor({ draft, values, onSave, onBack, onPreview = null }: TemplateEditorProps) {
  const { t } = useTheme();
  const nameId = useId();
  const nameField = useRef<HTMLInputElement>(null);
  const [name, setName] = useState(draft.name);
  const [blocks, setBlocks] = useState<EditorBlock[]>(draft.blocks);
  const [problem, setProblem] = useState<DraftProblem | null>(null);
  const [saving, setSaving] = useState(false);
  const [failed, setFailed] = useState(false);
  const [inserted, setInserted] = useState<string | null>(null);
  // „Vorschau testen": what the model wrote per section (by the block's key) and for which instruction —
  // an instruction changed since then shows nothing of it — and whether it is working.
  const [written, setWritten] = useState<Record<string, Written>>({});
  const [previewing, setPreviewing] = useState<'idle' | 'working' | 'failed'>('idle');
  const soonId = useId();
  const focused = useRef<FocusedField | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (timer.current) clearTimeout(timer.current);
    };
  }, []);

  const flash = (id: string): void => {
    setInserted(id);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setInserted(null), INSERTED_MS);
  };

  const addBlock = (block: EditorBlock, id: string): void => {
    setBlocks((current) => [...current, block]);
    setProblem(null);
    flash(id);
  };

  /** A fact goes to the cursor of the field last used; without one it is added as a text block. */
  const insertPlaceholder = (placeholder: Placeholder): void => {
    const token = placeholderToken(placeholder);
    const target = focused.current;
    const block = target ? blocks.find((item) => item.key === target.key) : undefined;
    if (!target || !block || !target.element.isConnected) {
      addBlock({ type: 'text', text: token, key: blockKey() }, `placeholder-${placeholder}`);
      return;
    }
    const current = (block as unknown as Record<string, unknown>)[target.field];
    const { value, cursor } = insertToken(typeof current === 'string' ? current : '', target.element.selectionStart, target.element.selectionEnd, token);
    setBlocks((items) => updateBlock(items, target.key, { [target.field]: value }));
    flash(`placeholder-${placeholder}`);
    requestAnimationFrame(() => {
      target.element.focus();
      target.element.setSelectionRange(cursor, cursor);
    });
  };

  const testPreview = async (): Promise<void> => {
    if (!onPreview) return;
    const sections = blocks.filter((block) => block.type === 'section');
    if (sections.length === 0) return;
    setPreviewing('working');
    try {
      const texts = await onPreview(toStructure(blocks));
      if (!alive.current) return;
      setWritten(Object.fromEntries(sections.map((block, index) => [block.key, { text: texts[index] ?? '', instruction: block.instruction }])));
      setPreviewing('idle');
    } catch {
      if (alive.current) setPreviewing('failed');
    }
  };

  const submit = async (): Promise<void> => {
    const found = draftProblem({ name, blocks });
    setProblem(found);
    setFailed(false);
    if (found === 'name') {
      nameField.current?.focus();
      return;
    }
    if (found) return;
    setSaving(true);
    const saved = await onSave({ ...draft, name, blocks });
    if (!alive.current) return;
    setSaving(false);
    // On success the panel closes the editor; a refusal stays here with the work kept.
    if (!saved) setFailed(true);
  };

  const placeholderLabel = (placeholder: Placeholder): string => t(`transcriptionTemplateInsert_${placeholder}`);
  const shortcutLabel = (shortcut: Shortcut): string => t(`transcriptionTemplateShortcut_${shortcut}`);
  const problemText: Record<DraftProblem, string> = {
    name: t('transcriptionTemplateProblemName'),
    empty: t('transcriptionTemplateProblemEmpty'),
    tooManyBlocks: t('transcriptionTemplateProblemTooMany'),
    noInstruction: t('transcriptionTemplateProblemInstruction'),
  };

  return (
    // As high as the export's cards (622px): the strip with the name stays, the rest scrolls (ki-chat).
    <Card className="flex h-[622px] min-w-0 flex-col overflow-hidden">
      {/* The Atlas proposal: ← and „Vorlage bearbeiten" as the strip's small capitals, a rule, then the
          template's name as a title to type over (a pencil says so), „Speichern" at the end. */}
      {/* 53px, as „Vorlage wählen“ in its place: the 36px „Speichern“, 8px above and below, the rule. */}
      <CardStrip className="flex items-center gap-3 py-2">
        <IconAction label={t('transcriptionTemplateBack')} onClick={onBack}>
          <ArrowLeft {...ICON} />
        </IconAction>
        <Eyebrow asChild>
          <h2 className="shrink-0">{t('transcriptionTemplateEditorTitle')}</h2>
        </Eyebrow>
        <Separator orientation="vertical" className="data-[orientation=vertical]:h-6" />
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <Label htmlFor={nameId} className="sr-only">
            {t('transcriptionTemplateNameLabel')}
          </Label>
          <Input
            id={nameId}
            ref={nameField}
            variant="title"
            className="w-auto min-w-0 field-sizing-content"
            value={name}
            maxLength={TEMPLATE_NAME_MAX}
            placeholder={t('transcriptionTemplateNameLabel')}
            aria-invalid={problem === 'name' || undefined}
            onChange={(event) => {
              setName(event.target.value);
              if (problem === 'name') setProblem(null);
            }}
          />
          {/* Clicking the pencil puts the cursor in the name. */}
          <label htmlFor={nameId} className="flex shrink-0 cursor-text text-on-surface-variant">
            <PenLine {...ICON} />
          </label>
        </div>
        {/* 14px text, 36px high, as „Vorschau testen“ (DS `size="md"`). */}
        <Button type="button" size="md" className="shrink-0" disabled={saving} onClick={() => void submit()}>
          {saving ? <Spinner size="sm" label={t('transcriptionTemplateSaving')} /> : null}
          {t('transcriptionTemplateSave')}
        </Button>
      </CardStrip>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="grid items-start gap-8 p-6 lg:grid-cols-2">
          {/* 24px between the palette and „Vorlage bearbeiten“ (and the notices above them). */}
          <div className="flex min-w-0 flex-col gap-6">
            {problem && (
              <Alert tone="warning">
                <AlertDescription>{problemText[problem]}</AlertDescription>
              </Alert>
            )}
            {failed && (
              <Alert tone="error">
                <AlertDescription>{t('transcriptionTemplateSaveFailed')}</AlertDescription>
              </Alert>
            )}
            <section className="flex flex-col gap-stack-md">
              {/* As high as the row of „So sieht das Ergebnis aus“ and its 36px button, so the two titles
                  stand on one line (the Atlas proposal). */}
              <div className="flex min-h-9 items-center">
                <Eyebrow asChild tone="muted">
                  <h3>{t('transcriptionTemplatePalette')}</h3>
                </Eyebrow>
              </div>
              {/* ki-chat: one frame, a row per group — its name on the left, its blocks on the right. */}
              <div className="flex flex-col divide-y divide-outline-variant rounded-xl border border-outline-variant px-5">
                <PaletteGroup label={t('transcriptionTemplatePaletteFacts')}>
                  {PLACEHOLDERS.map((placeholder) => <PaletteButton key={placeholder} id={`placeholder-${placeholder}`} label={placeholderLabel(placeholder)} inserted={inserted} onClick={() => insertPlaceholder(placeholder)} />)}
                </PaletteGroup>
                <PaletteGroup label={t('transcriptionTemplatePaletteFixed')}>
                  <PaletteButton id="heading" label={t('transcriptionTemplateInsertHeading')} inserted={inserted} onClick={() =>
                    addBlock({ type: 'heading', level: 2, text: t('transcriptionTemplateNewHeading'), key: blockKey() }, 'heading')} />
                  <PaletteButton id="text" label={t('transcriptionTemplateInsertText')} inserted={inserted} onClick={() =>
                    addBlock({ type: 'text', text: t('transcriptionTemplateNewText'), key: blockKey() }, 'text')} />
                  <PaletteButton id="divider" label={t('transcriptionTemplateInsertDivider')} inserted={inserted} onClick={() => addBlock({ type: 'divider', key: blockKey() }, 'divider')} />
                </PaletteGroup>
                <PaletteGroup label={t('transcriptionTemplatePaletteAi')}>
                  {SHORTCUTS.map((shortcut) =>
                    <PaletteButton key={shortcut} id={`ai-${shortcut}`} variant="tinted-ai" label={shortcutLabel(shortcut)} inserted={inserted} onClick={() =>
                      addBlock(
                        {
                          type: 'section',
                          key: blockKey(),
                          heading: t(`transcriptionTemplateSection_${shortcut}_heading`),
                          instruction: t(`transcriptionTemplateSection_${shortcut}_instruction`),
                        },
                        `ai-${shortcut}`,
                      )} />
                  )}
                  <PaletteButton id="ai-free" variant="tinted-ai-dashed" label={t('transcriptionTemplateShortcut_free')} inserted={inserted} onClick={() =>
                    addBlock({ type: 'section', key: blockKey(), heading: '', instruction: '' }, 'ai-free')} />
                </PaletteGroup>
              </div>
            </section>
            <section className="flex flex-col gap-stack-md">
              <Eyebrow asChild tone="muted">
                <h3>{t('transcriptionTemplateBlocks')}</h3>
              </Eyebrow>
              <BlockList
                blocks={blocks}
                onChange={(change) => {
                  setBlocks(change);
                  setProblem(null);
                }}
                onFocusField={(field) => {
                  focused.current = field;
                }}
              />
              {/* ki-chat's legend: a square in each colour. */}
              <ul className="m-0 flex list-none flex-wrap gap-x-6 gap-y-2 p-0 text-sm text-on-surface-variant">
                <li className="flex items-center gap-2">
                  <span aria-hidden="true" className="size-3.5 rounded-sm border-[1.5px] border-primary" />
                  {t('transcriptionTemplateLegendFixed')}
                </li>
                <li className="flex items-center gap-2">
                  <span aria-hidden="true" className="size-3.5 rounded-sm border-[1.5px] border-ai" />
                  {t('transcriptionTemplateLegendAi')}
                </li>
              </ul>
            </section>
          </div>
          <section className="flex min-w-0 flex-col gap-stack-md">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Eyebrow asChild tone="muted">
                <h3>{t('transcriptionTemplateLooksLike')}</h3>
              </Eyebrow>
              {/* 36px with 14px text (ki-chat, DS `size="md"`). */}
              <Button
                type="button"
                size="md"
                disabled={!onPreview || previewing === 'working' || !blocks.some((block) => block.type === 'section')}
                aria-describedby={onPreview ? undefined : soonId}
                onClick={() => void testPreview()}
              >
                {previewing === 'working' ? <Spinner size="sm" label={t('transcriptionSummaryWorking')} /> : <FlaskConical {...ICON} />}
                {t('transcriptionTemplatePreviewTest')}
              </Button>
            </div>
            {!onPreview && (
              <p id={soonId} className="m-0 text-xs text-on-surface-variant">
                {t('transcriptionTemplatePreviewSoon')}
              </p>
            )}
            <Alert tone="info">
              <AlertDescription>{t('transcriptionTemplatePreviewNotice')}</AlertDescription>
            </Alert>
            {previewing === 'failed' && (
              <Alert tone="warning">
                <AlertDescription>{t('transcriptionTemplatePreviewFailed')}</AlertDescription>
              </Alert>
            )}
            {/* The Atlas proposal: a framed page on the darker surface, 24px inside, 20px between its blocks. */}
            <div className="rounded-xl border border-outline-variant bg-surface p-6">
              <div className="flex flex-col gap-5">
                <Preview blocks={blocks} values={values} written={written} working={previewing === 'working'} testable={onPreview !== null} />
              </div>
            </div>
          </section>
        </div>
      </div>
    </Card>
  );
}

/** A palette button („+ Titel“) that says „Eingefügt“ for a moment after its use. */
function PaletteButton({
  id,
  label,
  inserted,
  onClick,
  variant = 'tinted',
}: {
  id: string;
  label: string;
  inserted: string | null;
  onClick: () => void;
  /** ki-chat: what is filled in or fixed in the accent colour, what the AI writes in the AI colour. */
  variant?: 'tinted' | 'tinted-ai' | 'tinted-ai-dashed';
}) {
  const { t } = useTheme();
  return (
    <Button
      type="button"
      variant={variant}
      // 28px (ki-chat's palette, DS `size="xs"`).
      size="xs"
      // The button must not take the focus (and the cursor) from the field a fact goes into.
      onMouseDown={(event) => event.preventDefault()}
      onClick={onClick}
    >
      {inserted === id ? (
        <>
          <Check {...ICON} />
          <span aria-live="polite">{t('transcriptionTemplateInserted')}</span>
        </>
      ) : (
        <>
          <span aria-hidden="true">+</span>
          {label}
        </>
      )}
    </Button>
  );
}

/** One row of the palette: the group's name on the left, its buttons on the right (one column on a phone). */
function PaletteGroup({ label, children }: { label: string; children: ReactNode }) {
  const id = useId();
  return (
    // As ki-chat: a 120px name column („Statische Elemente:“ on two lines), 18px above and below, 10px
    // between wrapped lines of blocks — the palette is 288px in the editor's 554px column.
    <div role="group" aria-labelledby={id} className="grid gap-x-4 gap-y-2 py-4.5 sm:grid-cols-[7.5rem_1fr]">
      <span id={id} className="pt-1 text-sm font-semibold text-on-surface-variant">
        {label}:
      </span>
      <div className="flex flex-wrap gap-x-2 gap-y-2.5">{children}</div>
    </div>
  );
}

/** The name a block's controls carry: its type and the start of its text. */
function useBlockName(): (block: EditorBlock) => string {
  const { t } = useTheme();
  return (block) => {
    const type = {
      heading: t('transcriptionTemplateTypeHeading'),
      text: t('transcriptionTemplateTypeText'),
      divider: t('transcriptionTemplateTypeDivider'),
      section: t('transcriptionTemplateTypeSection'),
    }[block.type];
    const text = block.type === 'section' ? block.heading : block.type === 'divider' ? '' : block.text;
    const start = text.trim().slice(0, 40);
    return start ? `${type}: ${start}` : type;
  };
}

function BlockList({
  blocks,
  onChange,
  onFocusField,
}: {
  blocks: EditorBlock[];
  onChange: (next: EditorBlock[]) => void;
  onFocusField: (field: FocusedField) => void;
}) {
  const { t } = useTheme();
  const blockName = useBlockName();
  if (blocks.length === 0) return <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionTemplateNoBlocks')}</p>;
  const keys = blocks.map((block) => block.key);
  const byKey = new Map(blocks.map((block) => [block.key, block]));
  const noop = () => {};
  // The Atlas proposal: a block is dragged by its grip (DS `handleOnly`, so its fields stay fields); the
  // arrows stay for a step at a time.
  return (
    <Sortable
      value={{ blocks: keys }}
      strategy="vertical"
      onValueCommit={(next) => onChange((next.blocks ?? keys).flatMap((key) => byKey.get(key) ?? []))}
    >
      <SortableGroup value="blocks" items={keys} asChild unstyled>
        <ol aria-label={t('transcriptionTemplateBlocks')} className="m-0 flex list-none flex-col gap-stack-md p-0">
          {blocks.map((block, index) => (
            <SortableItem key={block.key} value={block.key} asChild handleOnly>
              <li>
                <BlockEditor
                  block={block}
                  first={index === 0}
                  last={index === blocks.length - 1}
                  name={blockName(block)}
                  onMove={(direction) => onChange(moveBlock(blocks, index, direction))}
                  onDelete={() => onChange(removeBlock(blocks, block.key))}
                  onUpdate={(change) => onChange(updateBlock(blocks, block.key, change))}
                  onFocusField={onFocusField}
                />
              </li>
            </SortableItem>
          ))}
        </ol>
      </SortableGroup>
      {/* The carried block: its card as it is, lifted; nothing in it reacts. */}
      <SortableOverlay lift="row">
        {({ value }) => {
          const block = byKey.get(value);
          return block ? (
            <div inert>
              <BlockEditor block={block} first last name={blockName(block)} onMove={noop} onDelete={noop} onUpdate={noop} onFocusField={noop} />
            </div>
          ) : null;
        }}
      </SortableOverlay>
    </Sortable>
  );
}

function BlockEditor({
  block,
  first,
  last,
  name,
  onMove,
  onDelete,
  onUpdate,
  onFocusField,
}: {
  block: EditorBlock;
  first: boolean;
  last: boolean;
  name: string;
  onMove: (direction: -1 | 1) => void;
  onDelete: () => void;
  onUpdate: (change: Partial<Omit<EditorBlock, 'key' | 'type'>>) => void;
  onFocusField: (field: FocusedField) => void;
}) {
  const { t } = useTheme();
  const focus =
    (field: FocusedField['field']) =>
    (event: React.FocusEvent<HTMLInputElement | HTMLTextAreaElement>): void =>
      onFocusField({ key: block.key, field, element: event.currentTarget });
  const typeLabel = {
    heading: t('transcriptionTemplateTypeHeading'),
    text: t('transcriptionTemplateTypeText'),
    divider: t('transcriptionTemplateTypeDivider'),
    section: t('transcriptionTemplateTypeSection'),
  }[block.type];

  const ai = block.type === 'section';
  return (
    // The Atlas proposal: a framed card on the darker surface, 14px above and below, 16px at the sides,
    // 10px between its rows — the type with the arrows, the fields at full width, the trash at the end.
    <div className="flex flex-col gap-2.5 rounded-xl border border-outline-variant bg-surface px-4 py-3.5">
      <div className="flex items-center gap-2">
        <span className={`flex items-center gap-2 text-[11px] leading-4 font-bold uppercase tracking-[0.06em] ${ai ? 'text-ai' : 'text-primary'}`}>
          <span aria-hidden="true" className="size-1.5 rounded-full bg-current" />
          {typeLabel}
        </span>
        <span className="ml-auto flex items-center gap-0.5">
          <IconAction size="icon-sm" label={`${t('transcriptionTemplateMoveUp')}: ${name}`} disabled={first} onClick={() => onMove(-1)}>
            <ChevronUp {...ICON} />
          </IconAction>
          <IconAction size="icon-sm" label={`${t('transcriptionTemplateMoveDown')}: ${name}`} disabled={last} onClick={() => onMove(1)}>
            <ChevronDown {...ICON} />
          </IconAction>
          {/* The grip (⠿): drag the block, or move it with the keyboard (space, arrows, space). */}
          <SortableItemHandle vertical size="icon-sm" label={`${t('transcriptionTemplateDrag')}: ${name}`} />
        </span>
      </div>
      <div className="flex min-w-0 flex-col gap-2.5">
        {block.type === 'heading' ? (
          <div className="flex flex-wrap items-center gap-stack-sm">
            <Select value={String(block.level)} onValueChange={(value) => onUpdate({ level: Number(value) as 1 | 2 | 3 })}>
              <SelectTrigger size="sm" aria-label={t('transcriptionTemplateHeadingLevel')} className="w-28">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {([1, 2, 3] as const).map((level) => (
                  <SelectItem key={level} value={String(level)}>
                    {`H${level} (${'#'.repeat(level)})`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Input
              size="sm"
              value={block.text}
              maxLength={TEMPLATE_TEXT_MAX}
              aria-label={t('transcriptionTemplateTypeHeading')}
              placeholder={t('transcriptionTemplateHeadingPlaceholder')}
              onFocus={focus('text')}
              onChange={(event) => onUpdate({ text: event.target.value })}
              className="min-w-40 flex-1"
            />
          </div>
        ) : block.type === 'text' ? (
          <Textarea
            size="sm"
            value={block.text}
            rows={1}
            maxLength={TEMPLATE_TEXT_MAX}
            aria-label={t('transcriptionTemplateTypeText')}
            placeholder={t('transcriptionTemplateTextPlaceholder')}
            onFocus={focus('text')}
            onChange={(event) => onUpdate({ text: event.target.value })}
          />
        ) : block.type === 'section' ? (
          <>
            <Input
              size="sm"
              value={block.heading}
              maxLength={TEMPLATE_TEXT_MAX}
              aria-label={t('transcriptionTemplateSectionHeading')}
              placeholder={t('transcriptionTemplateSectionHeadingPlaceholder')}
              onFocus={focus('heading')}
              onChange={(event) => onUpdate({ heading: event.target.value })}
            />
            {/* What the model is told to write, in the AI colour (DS `variant="ai"`). */}
            <Textarea
              size="sm"
            size="sm"
              variant="ai"
              value={block.instruction}
              rows={2}
              maxLength={TEMPLATE_TEXT_MAX}
              aria-label={t('transcriptionTemplateInstruction')}
              placeholder={t('transcriptionTemplateInstructionPlaceholder')}
              onFocus={focus('instruction')}
              onChange={(event) => onUpdate({ instruction: event.target.value })}
            />
          </>
        ) : null}
      </div>
      <div className="flex justify-end">
        <IconAction size="icon-sm" label={`${t('transcriptionTemplateRemoveBlock')}: ${name}`} variant="ghost-destructive" onClick={onDelete}>
          <Trash2 {...ICON} />
        </IconAction>
      </div>
    </div>
  );
}

/**
 * The template as it will look: fixed blocks with the facts filled in, as Markdown; a section as its
 * heading (with ki-chat's ↻, off: no section is written again on its own yet) over what the model wrote
 * for it in a test of its current instruction, or a note that nothing is written yet — or, while the
 * server cannot test (`testable` false), what the model is told to write.
 */
function Preview({
  blocks,
  values,
  written,
  working,
  testable,
}: {
  blocks: readonly EditorBlock[];
  values: PlaceholderValues;
  written: Readonly<Record<string, Written>>;
  working: boolean;
  testable: boolean;
}) {
  const { t } = useTheme();
  if (blocks.length === 0) return <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionTemplateNoBlocks')}</p>;
  // Each block on its own, so the column's 20px gap is the only space between them (the Atlas proposal):
  // a heading at 24px (H1), a fixed text („Datum: … · Teilnehmer: …“) at 14px on a 22px line, muted, a rule.
  const parts: ReactNode[] = [];
  for (const block of blocks) {
    if (block.type !== 'section') {
      parts.push(
        <Markdown key={block.key} className="[&_p]:text-sm [&_p]:leading-[22px] [&_p]:text-on-surface-variant">
          {blockMarkdown(block, values, () => '')}
        </Markdown>,
      );
      continue;
    }
    const heading = fillPlaceholders(block.heading, values).trim();
    const test = written[block.key];
    const text = test && test.instruction === block.instruction ? test.text : '';
    const instruction = block.instruction.trim();
    parts.push(
      <div key={block.key} className="flex flex-col gap-1.5">
        <div className="flex items-center gap-1">
          {heading ? <h3 className="m-0 text-lg font-bold text-on-surface">{heading}</h3> : null}
          <IconAction size="icon-sm" variant="ghost" label={t('transcriptionTemplateRegenerateSection')} disabled>
            <RefreshCw aria-hidden="true" className="size-3.5" />
          </IconAction>
        </div>
        {working ? (
          <div className="flex flex-col gap-2" aria-hidden="true">
            <Skeleton className="h-3 w-full" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        ) : text ? (
          <Markdown>{text}</Markdown>
        ) : (
          <p className="m-0 text-sm italic text-on-surface-variant">
            {testable
              ? t('transcriptionTemplateNotGenerated')
              : instruction
                ? t('transcriptionTemplateModelWrites').replace('{instruction}', instruction)
                : t('transcriptionTemplateNoInstruction')}
          </p>
        )}
      </div>,
    );
  }
  return <>{parts}</>;
}
