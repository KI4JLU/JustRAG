import { useId, useMemo, useState, type ReactNode } from 'react';
import { ArrowLeft, BookOpen, Clock, FileText, Save, SlidersHorizontal, Trash2, Users } from 'lucide-react';
import {
  Badge,
  Button,
  Card,
  CardStrip,
  Eyebrow,
  IconAction,
  IconTile,
  Input,
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
  ItemTrigger,
  Label,
  SegmentedControl,
  SwitchRow,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { SpeakerBlock } from './blocks';
import { FormattedTranscript } from './FormattedTranscript';
import { PRESET_IDS, formatBlocks, type PresetId, type TranscriptFormat } from './transcriptFormat';
import type { FormatController } from './useTranscriptFormat';

/** The preset's icon (the Atlas proposal). */
const PRESET_ICONS: Record<PresetId, ReactNode> = {
  dialog: <SlidersHorizontal aria-hidden="true" />,
  reading: <BookOpen aria-hidden="true" />,
  timecodes: <Clock aria-hidden="true" />,
  bySpeaker: <Users aria-hidden="true" />,
  plain: <FileText aria-hidden="true" />,
};

const SWITCHES = [
  ['speakers', 'transcriptionFormatSpeakers'],
  ['timestamps', 'transcriptionFormatTimestamps'],
  ['anonymize', 'transcriptionFormatAnonymize'],
  ['avatars', 'transcriptionFormatAvatars'],
  ['bubbles', 'transcriptionFormatBubbles'],
] as const satisfies readonly (readonly [keyof TranscriptFormat, string])[];

/** A small-capitals title over a part of the page. */
function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <Eyebrow asChild tone="muted">
        <h3 id={id}>{title}</h3>
      </Eyebrow>
      {children}
    </section>
  );
}

export interface FormatEditorProps {
  formatting: FormatController;
  blocks: readonly SpeakerBlock[];
  speakerName: (block: SpeakerBlock) => string;
  colorOf: (block: SpeakerBlock) => string;
  onBack: () => void;
}

/**
 * „Formatierung anpassen“ (the Atlas proposal, ki-chat's transcript settings): the presets, the switches,
 * the order, which speakers are shown, and saving the layout as one's own — beside the transcript as it
 * then looks. Every change applies at once and is remembered; the arrow goes back to the full text.
 */
export function FormatEditor({ formatting, blocks, speakerName, colorOf, onBack }: FormatEditorProps) {
  const { t } = useTheme();
  const toast = useToast();
  const nameId = useId();
  const soonId = useId();
  const [name, setName] = useState('');
  const [saving, setSaving] = useState(false);
  const { format, preset, own, setFormat, choosePreset, chooseOwn, saved } = formatting;

  // Each speaker once, in the order they first speak, with the block that gives its colour.
  const speakers = useMemo(() => {
    const seen = new Map<string, SpeakerBlock>();
    for (const block of blocks) {
      const speaker = speakerName(block);
      if (!seen.has(speaker)) seen.set(speaker, block);
    }
    return [...seen.entries()];
  }, [blocks, speakerName]);

  const anonymous = (n: number): string => t('transcriptionFormatAnonymous').replace('{n}', String(n));
  const formatted = formatBlocks(blocks, format, speakerName, anonymous);

  const save = async (): Promise<void> => {
    if (!name.trim()) {
      toast.error(t('transcriptionFormatNameRequired'));
      return;
    }
    setSaving(true);
    const result = await formatting.save(name);
    setSaving(false);
    if (result) toast.success(t('transcriptionFormatSaved').replace('{name}', result.name));
    else toast.error(t('transcriptionFormatSaveFailed'));
  };

  const card = (id: PresetId) => {
    const active = preset === id;
    return (
      <Item key={id} asChild variant={active ? 'selected' : 'outline'} className="min-w-0 flex-col items-stretch gap-2">
        {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the DS Item as a button (its `asChild`) */}
        <button type="button" aria-pressed={active} onClick={() => choosePreset(id)}>
          <span className="flex min-w-0 items-center gap-3">
            <IconTile tone={active ? 'solid' : 'neutral'} size="sm" className="rounded-lg">
              {PRESET_ICONS[id]}
            </IconTile>
            <span className="min-w-0 flex-1 font-semibold text-on-surface">{t(`transcriptionFormatPreset_${id}`)}</span>
            {active && <Badge tone="primary" className="shrink-0">{t('transcriptionTemplateActive')}</Badge>}
          </span>
          <span className="text-sm text-on-surface-variant">{t(`transcriptionFormatPreset_${id}_hint`)}</span>
        </button>
      </Item>
    );
  };

  return (
    // As high as the export's cards (622px): the strip stays, the rest scrolls.
    <Card className="flex h-[622px] min-w-0 flex-col overflow-hidden">
      <CardStrip className="flex items-center gap-2 py-2.5">
        <IconAction label={t('transcriptionFormatBack')} onClick={onBack}>
          <ArrowLeft aria-hidden="true" className="size-4" />
        </IconAction>
        <Eyebrow asChild>
          <h2 className="min-w-0 flex-1 truncate">{t('transcriptionFormatEditorTitle')}</h2>
        </Eyebrow>
      </CardStrip>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="grid items-start gap-8 p-6 lg:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-6">
            <Section title={t('transcriptionFormatPresets')}>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">{PRESET_IDS.map(card)}</div>
            </Section>
            {saved.list.length > 0 && (
              <Section title={t('transcriptionFormatOwnList')}>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  {saved.list.map((one) => (
                    <Item key={one.id} variant={own?.id === one.id ? 'selected' : 'outline'} className="min-w-0">
                      <ItemMedia>
                        <IconTile tone={own?.id === one.id ? 'solid' : 'neutral'} size="sm" className="rounded-lg">
                          <SlidersHorizontal aria-hidden="true" />
                        </IconTile>
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle>
                          <ItemTrigger onClick={() => chooseOwn(one)}>{one.name}</ItemTrigger>
                        </ItemTitle>
                        {own?.id === one.id ? (
                          <ItemDescription>{t('transcriptionTemplateActive')}</ItemDescription>
                        ) : null}
                      </ItemContent>
                      <ItemActions>
                        <IconAction
                          size="icon-sm"
                          variant="ghost-destructive"
                          label={t('transcriptionFormatDelete').replace('{name}', one.name)}
                          onClick={() => {
                            void formatting.remove(one.id).then((ok) => {
                              if (!ok) toast.error(t('transcriptionFormatDeleteFailed'));
                            });
                          }}
                        >
                          <Trash2 aria-hidden="true" className="size-4" />
                        </IconAction>
                      </ItemActions>
                    </Item>
                  ))}
                </div>
              </Section>
            )}
            <Section title={t('transcriptionFormatAdjust')}>
              <div className="flex flex-col gap-4 rounded-xl border border-outline-variant p-4">
                <div className="flex flex-col">
                  {SWITCHES.map(([key, label]) => (
                    <SwitchRow
                      key={key}
                      // 14px in the text colour: the card's main text (DS `size="md"`).
                      size="md"
                      label={t(label)}
                      checked={format[key]}
                      onCheckedChange={(checked) => setFormat({ [key]: checked })}
                    />
                  ))}
                </div>
                <Section title={t('transcriptionFormatOrder')}>
                  {/* The Atlas proposal: across the card's width, two equal halves. */}
                  <SegmentedControl
                    className="grid w-full auto-cols-fr grid-flow-col"
                    aria-label={t('transcriptionFormatOrder')}
                    value={format.order}
                    onValueChange={(value) => setFormat({ order: value === 'speaker' ? 'speaker' : 'chronological' })}
                    options={[
                      { value: 'chronological', label: t('transcriptionFormatOrderChronological') },
                      { value: 'speaker', label: t('transcriptionFormatOrderSpeaker') },
                    ]}
                  />
                </Section>
                <Section title={t('transcriptionFormatShowSpeakers')}>
                  <div className="flex flex-wrap gap-2">
                    {speakers.map(([speaker, block]) => {
                      const shown = !format.hidden.includes(speaker);
                      return (
                        <Button
                          key={speaker}
                          type="button"
                          variant="chip"
                          size="sm"
                          aria-pressed={shown}
                          className="w-auto"
                          onClick={() =>
                            setFormat({ hidden: shown ? [...format.hidden, speaker] : format.hidden.filter((one) => one !== speaker) })
                          }
                        >
                          <span aria-hidden="true" className="size-2 shrink-0 rounded-full" style={{ background: colorOf(block) }} />
                          {speaker}
                        </Button>
                      );
                    })}
                  </div>
                </Section>
                <Section title={t('transcriptionFormatSaveTitle')}>
                  <div className="flex flex-col gap-2.5">
                    <Label htmlFor={nameId} className="sr-only">
                      {t('transcriptionFormatName')}
                    </Label>
                    <Input
                      id={nameId}
                      value={name}
                      placeholder={t('transcriptionFormatName')}
                      disabled={!saved.available}
                      onChange={(event) => setName(event.target.value)}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="control"
                      disabled={!saved.available || saving}
                      aria-describedby={saved.available ? undefined : soonId}
                      onClick={() => void save()}
                    >
                      <Save aria-hidden="true" className="size-4" />
                      {t('transcriptionFormatSave')}
                    </Button>
                    {!saved.available && (
                      <p id={soonId} className="m-0 text-xs text-on-surface-variant">
                        {t('transcriptionFormatSaveSoon')}
                      </p>
                    )}
                  </div>
                </Section>
              </div>
            </Section>
          </div>
          <Section title={t('transcriptionTemplateLooksLike')}>
            <div className="rounded-xl border border-outline-variant p-4">
              <FormattedTranscript blocks={formatted} format={format} colorOf={colorOf} />
            </div>
          </Section>
        </div>
      </div>
    </Card>
  );
}
