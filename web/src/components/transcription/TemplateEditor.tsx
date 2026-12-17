import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { ArrowDown, ArrowLeft, ArrowUp, Check, PenLine, Trash2 } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Card,
  CardContent,
  CardStrip,
  Eyebrow,
  IconAction,
  Input,
  Label,
  Markdown,
  PanelSection,
  Select,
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

const ICON = { 'aria-hidden': true, className: 'size-4' } as const;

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
}

/**
 * The template editor: the name, the palette (the transcript's facts, fixed text, sections the
 * model writes), the blocks in order (moved with arrows, deleted) and, beside them, the template as
 * it will look with the facts filled in. A section shows what it is told to write, not a sample of
 * it: the model has no route for a trial yet. Saving makes the template the one in use.
 */
export function TemplateEditor({ draft, values, onSave, onBack }: TemplateEditorProps) {
  const { t } = useTheme();
  const nameId = useId();
  const nameField = useRef<HTMLInputElement>(null);
  const [name, setName] = useState(draft.name);
  const [blocks, setBlocks] = useState<EditorBlock[]>(draft.blocks);
  const [problem, setProblem] = useState<DraftProblem | null>(null);
  const [saving, setSaving] = useState(false);
  const [failed, setFailed] = useState(false);
  const [inserted, setInserted] = useState<string | null>(null);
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
    <Card className="flex min-w-0 flex-col">
      {/* The Atlas proposal: ← and „Vorlage bearbeiten" as the strip's small capitals, a rule, then the
          template's name as a title to type over (a pencil says so), „Speichern" at the end. */}
      <CardStrip size="sm" className="flex items-center gap-3">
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
        <Button type="button" className="shrink-0" disabled={saving} onClick={() => void submit()}>
          {saving ? <Spinner size="sm" label={t('transcriptionTemplateSaving')} /> : null}
          {t('transcriptionTemplateSave')}
        </Button>
      </CardStrip>
      <CardContent className="grid gap-stack-lg lg:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-stack-lg">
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
          <PanelSection title={t('transcriptionTemplatePalette')}>
            <div className="flex flex-col gap-stack-md">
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
                  <PaletteButton key={shortcut} id={`ai-${shortcut}`} label={shortcutLabel(shortcut)} inserted={inserted} onClick={() =>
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
                <PaletteButton id="ai-free" label={t('transcriptionTemplateShortcut_free')} inserted={inserted} onClick={() =>
                  addBlock({ type: 'section', key: blockKey(), heading: '', instruction: '' }, 'ai-free')} />
              </PaletteGroup>
            </div>
          </PanelSection>
          <PanelSection title={t('transcriptionTemplateBlocks')}>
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
            <div className="flex flex-wrap items-center gap-stack-sm">
              <Badge tone="neutral">{t('transcriptionTemplateLegendFixed')}</Badge>
              <Badge tone="secondary">{t('transcriptionTemplateLegendAi')}</Badge>
            </div>
          </PanelSection>
        </div>
        <PanelSection title={t('transcriptionTemplateLooksLike')}>
          <Card>
            <CardContent className="flex flex-col gap-stack-md">
              <Preview blocks={blocks} values={values} />
            </CardContent>
          </Card>
        </PanelSection>
      </CardContent>
    </Card>
  );
}

/** A palette button that says „Eingefügt“ for a moment after its use. */
function PaletteButton({ id, label, inserted, onClick }: { id: string; label: string; inserted: string | null; onClick: () => void }) {
  const { t } = useTheme();
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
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
        label
      )}
    </Button>
  );
}

function PaletteGroup({ label, children }: { label: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="flex flex-col gap-stack-sm">
      <Label id={id}>{label}</Label>
      <div className="flex flex-wrap gap-stack-sm">{children}</div>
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
  return (
    <ol aria-label={t('transcriptionTemplateBlocks')} className="m-0 flex list-none flex-col gap-stack-md p-0">
      {blocks.map((block, index) => (
        <li key={block.key}>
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
      ))}
    </ol>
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

  return (
    <Card>
      <CardContent className="flex flex-col gap-stack-sm">
        <div className="flex items-center gap-1">
          <Badge tone={block.type === 'section' ? 'secondary' : 'neutral'}>{typeLabel}</Badge>
          <span className="ml-auto flex items-center">
            <IconAction label={`${t('transcriptionTemplateMoveUp')}: ${name}`} disabled={first} onClick={() => onMove(-1)}>
              <ArrowUp {...ICON} />
            </IconAction>
            <IconAction label={`${t('transcriptionTemplateMoveDown')}: ${name}`} disabled={last} onClick={() => onMove(1)}>
              <ArrowDown {...ICON} />
            </IconAction>
            <IconAction label={`${t('transcriptionTemplateRemoveBlock')}: ${name}`} variant="ghost-destructive" onClick={onDelete}>
              <Trash2 {...ICON} />
            </IconAction>
          </span>
        </div>
        {block.type === 'heading' ? (
          <div className="flex flex-wrap items-center gap-stack-sm">
            <Select value={String(block.level)} onValueChange={(value) => onUpdate({ level: Number(value) as 1 | 2 | 3 })}>
              <SelectTrigger aria-label={t('transcriptionTemplateHeadingLevel')} className="w-28">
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
            value={block.text}
            rows={2}
            maxLength={TEMPLATE_TEXT_MAX}
            aria-label={t('transcriptionTemplateTypeText')}
            placeholder={t('transcriptionTemplateTextPlaceholder')}
            onFocus={focus('text')}
            onChange={(event) => onUpdate({ text: event.target.value })}
          />
        ) : block.type === 'section' ? (
          <>
            <Input
              value={block.heading}
              maxLength={TEMPLATE_TEXT_MAX}
              aria-label={t('transcriptionTemplateSectionHeading')}
              placeholder={t('transcriptionTemplateSectionHeadingPlaceholder')}
              onFocus={focus('heading')}
              onChange={(event) => onUpdate({ heading: event.target.value })}
            />
            <Textarea
              value={block.instruction}
              rows={3}
              maxLength={TEMPLATE_TEXT_MAX}
              aria-label={t('transcriptionTemplateInstruction')}
              placeholder={t('transcriptionTemplateInstructionPlaceholder')}
              onFocus={focus('instruction')}
              onChange={(event) => onUpdate({ instruction: event.target.value })}
            />
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}

/**
 * The template as it will look: fixed blocks with the facts filled in, as Markdown; a section as its
 * heading over what the model is told to write.
 */
function Preview({ blocks, values }: { blocks: readonly EditorBlock[]; values: PlaceholderValues }) {
  const { t } = useTheme();
  if (blocks.length === 0) return <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionTemplateNoBlocks')}</p>;
  // Fixed blocks next to each other are one Markdown text; a section breaks it.
  const parts: ReactNode[] = [];
  let markdown: string[] = [];
  const flush = (key: string): void => {
    if (markdown.length === 0) return;
    parts.push(<Markdown key={`md-${key}`}>{markdown.join('\n\n')}</Markdown>);
    markdown = [];
  };
  for (const block of blocks) {
    if (block.type !== 'section') {
      markdown.push(blockMarkdown(block, values, () => ''));
      continue;
    }
    flush(block.key);
    const heading = fillPlaceholders(block.heading, values).trim();
    parts.push(
      <div key={block.key} className="flex flex-col gap-1">
        {heading ? <h3 className="m-0 text-base font-semibold text-on-surface">{heading}</h3> : null}
        <p className="m-0 text-sm italic text-on-surface-variant">
          {block.instruction.trim() ? t('transcriptionTemplateModelWrites').replace('{instruction}', block.instruction.trim()) : t('transcriptionTemplateNoInstruction')}
        </p>
      </div>,
    );
  }
  flush('end');
  return <>{parts}</>;
}
