import { useContext, useEffect, useId, useRef, useState, useSyncExternalStore } from 'react';
import {
  Alert,
  AlertDescription,
  Card,
  Container,
  Grid,
  IconAction,
  InlineCitationCard,
  InlineCitationCardBody,
  InlineCitationCardTrigger,
  PageHeader,
  SegmentedControl,
  Spinner,
} from '@ki4jlu/design-system';
import { SlidersHorizontal, TriangleAlert, XIcon } from 'lucide-react';
import { useIsMobile } from '../hooks/useIsMobile';
import { useMediaQuery } from '../hooks/useMediaQuery';
import { useAuth } from '../contexts/AuthContext';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { ChromeSheet } from '../components/shell/ChromeSheet';
import { ChromeSheetContext } from '../components/shell/chromeSheetContext';
import { detectLanguage, fetchSuggestions, rephraseText, translateText } from '../components/translator/api';
import { GlossaryDialog } from '../components/translator/GlossaryDialog';
import { usePreferredTarget } from '../components/translator/usePreferredTarget';
import { TextBoard } from '../components/translator/TextBoard';
import { useTranslatorConfig } from '../components/translator/translatorConfig';
import { TranslatorSettings } from '../components/translator/TranslatorSettings';
import { readStoredSession } from '../components/translator/translatorSessionStorage';
import {
  parseSession,
  TRANSLATOR_MODES,
  TranslatorStore,
  type TranslatorApi,
} from '../components/translator/translatorStore';
import type { TranslatorConfig } from '../components/translator/types';
import { useGlossaries } from '../components/translator/useGlossaries';
import { sessionStore } from '../utils/sessionStore';

/** The button of the settings sheet on a phone. A constant: the frame keeps it while the sheet is open. */
const SETTINGS_ICON = <SlidersHorizontal aria-hidden="true" />;
const SETTINGS_BUTTON_ICON = <SlidersHorizontal aria-hidden="true" className="size-4" />;
const CLOSE_ICON = <XIcon aria-hidden="true" className="size-4" />;

/** From here the settings are a column beside the board (the board keeps its width); below, a card. */
const WIDE_QUERY = '(min-width: 1280px)';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'translator-content';

const API: TranslatorApi = {
  translate: translateText,
  rephrase: rephraseText,
  detect: detectLanguage,
  suggest: fetchSuggestions,
};

export interface TranslatorViewProps {
  /** What the store talks to; the translator's routes while left out (tests, stories). */
  api?: TranslatorApi;
}

/**
 * „Übersetzung": translate a text or rewrite it. The work area is the text board (source and
 * editable result side by side); the settings of the mode (live editing, glossaries, style) are
 * a button in the row of the modes: a column beside the board on a wide screen, a card from the button on a medium one (the sources card's pattern), the frame's sheet on a phone. The heading follows the mode. The state lives in the tab's session, so a reload keeps text and settings. Shown only
 * while the extension is switched on (`config.enabled`); a direct visit while it is off says so.
 */
export function TranslatorView({ api = API }: TranslatorViewProps) {
  const { t } = useTheme();
  const { status, config } = useTranslatorConfig();

  return (
    <AppChrome active="translator" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('translatorTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          {config?.enabled ? null : <PageHeader title={t('translatorTitle')} description={t('translatorDescription')} />}
          {status === 'idle' || status === 'loading' ? (
            <Spinner label={t('loading')} className="self-center" />
          ) : config === null ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('translatorUnavailable')}</AlertDescription>
            </Alert>
          ) : !config.enabled ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('translatorDisabled')}</AlertDescription>
            </Alert>
          ) : (
            <TranslatorWorkspace config={config} api={api} />
          )}
        </Container>
      </section>
    </AppChrome>
  );
}

/** The page's work area. Mounted once the config is known: the store starts from the preferred target. */
function TranslatorWorkspace({ config, api }: { config: TranslatorConfig; api: TranslatorApi }) {
  const { t, language } = useTheme();
  const { user } = useAuth();
  const id = useId();
  const { preferred } = usePreferredTarget(language);
  const glossaries = useGlossaries();
  const [manageGlossaries, setManageGlossaries] = useState(false);
  // The settings: on a phone the frame's sheet from the bottom edge (its button at the top right);
  // from `md` up a button in the row of the modes. Wide: it shows or hides a column beside the
  // board, open to start with. Medium: it opens a card over the page, as the chat's sources card
  // does (hover rests, a click or Enter pins it). Where there is no frame (a story, a test) the
  // column is always there.
  const framed = useContext(ChromeSheetContext) !== null;
  const isMobile = useIsMobile();
  const wide = useMediaQuery(WIDE_QUERY);
  const [columnShown, setColumnShown] = useState(true);
  const [cardOpen, setCardOpen] = useState(false);
  const column = !framed || (!isMobile && wide);
  const columnOpen = !framed || columnShown;
  // The card from the button belongs to a medium screen: a window that went wide and narrow again
  // does not bring an old one back.
  const [wasColumn, setWasColumn] = useState(column);
  if (wasColumn !== column) {
    setWasColumn(column);
    setCardOpen(false);
  }
  const toggleRef = useRef<HTMLButtonElement>(null);

  // The stored session is the signed-in user's own: another one's is deleted, not shown.
  const [store] = useState(() => {
    const storage = sessionStore();
    const stored = readStoredSession(storage, user.id);
    const created = new TranslatorStore(api, parseSession(stored, preferred), storage, user.id);
    created.setPreferences({ preferred, ui: language });
    return created;
  });
  useEffect(() => store.setPreferences({ preferred, ui: language }), [store, preferred, language]);
  // A store that was let go writes nothing more, so a late answer cannot put the text back after
  // sign-out; development runs the cleanup and the setup twice, hence `activate`.
  useEffect(() => {
    store.activate();
    return () => store.dispose();
  }, [store]);
  const state = useSyncExternalStore(store.subscribe, store.getState);

  const list = glossaries.data?.glossaries;
  useEffect(() => {
    store.setContext({ glossaryIds: list ? list.map((glossary) => glossary.id) : null, limits: config.limits });
  }, [store, list, config.limits]);

  const renderSettings = (closeSheet?: () => void) => (
    <TranslatorSettings
      id={`${id}-settings`}
      state={state}
      glossaries={list}
      glossariesFailed={glossaries.failed}
      onRetryGlossaries={() => void glossaries.reload()}
      onLive={(live) => store.setLive(live)}
      onShowChanges={(show) => store.setShowChanges(show)}
      onFormatted={(formatted) => store.setFormatted(formatted)}
      onScrollLock={(scrollLock) => store.setScrollLock(scrollLock)}
      onGlossaries={(ids) => store.setGlossaries(ids)}
      onManageGlossaries={() => {
        closeSheet?.();
        setManageGlossaries(true);
      }}
      onStyle={(style) => store.selectStyle(style)}
      onTone={(tone) => store.selectTone(tone)}
      onFormality={(formality) => store.selectFormality(formality)}
      onResetStyle={() => store.resetStyle()}
    />
  );

  const rephrase = state.mode === 'rephrase';
  const toggleLabel = t('translatorSettingsOpen');
  const closeColumn = (): void => {
    setColumnShown(false);
    // The close button goes with the column: focus returns to the button that shows it.
    toggleRef.current?.focus();
  };

  return (
    <>
      <PageHeader
        title={t(rephrase ? 'translatorTitleRephrase' : 'translatorTitle')}
        description={t(rephrase ? 'translatorDescriptionRephrase' : 'translatorDescription')}
      />
      <div className="flex items-center justify-between gap-stack-md">
        <SegmentedControl
          aria-label={t('translatorMode')}
          options={TRANSLATOR_MODES.map((option) => ({
            value: option,
            label: t(option === 'translate' ? 'translatorModeTranslate' : 'translatorModeRephrase'),
          }))}
          value={state.mode}
          onValueChange={(next) => {
            const choice = TRANSLATOR_MODES.find((option) => option === next);
            if (choice) store.switchMode(choice);
          }}
        />
        {!framed || isMobile ? null : column ? (
          <IconAction
            ref={toggleRef}
            label={toggleLabel}
            aria-pressed={columnShown}
            onClick={() => setColumnShown((shown) => !shown)}
          >
            {SETTINGS_BUTTON_ICON}
          </IconAction>
        ) : (
          <InlineCitationCard open={cardOpen} onOpenChange={setCardOpen}>
            <InlineCitationCardTrigger asChild>
              <IconAction label={toggleLabel}>{SETTINGS_BUTTON_ICON}</IconAction>
            </InlineCitationCardTrigger>
            <InlineCitationCardBody
              align="end"
              aria-label={t('translatorSettings')}
              // Long lists (glossaries) scroll in the card, which stays on the screen.
              className="flex max-h-(--radix-popover-content-available-height) w-80 flex-col gap-stack-lg overflow-y-auto p-4"
            >
              <CardHeader title={toggleLabel} closeLabel={t('close')} onClose={() => setCardOpen(false)} />
              {renderSettings(() => setCardOpen(false))}
            </InlineCitationCardBody>
          </InlineCitationCard>
        )}
      </div>
      <Grid cols={column && columnOpen ? 'aside' : 1} gap="lg">
        <TextBoard id={id} store={store} />
        {column && columnOpen ? (
          // The same card as the one from the button on a medium screen, standing beside the board.
          <aside aria-label={t('translatorSettings')} className="self-start">
            <Card className="flex flex-col gap-stack-lg p-4">
              <CardHeader title={toggleLabel} closeLabel={t('close')} onClose={framed ? closeColumn : null} />
              {renderSettings()}
            </Card>
          </aside>
        ) : null}
      </Grid>
      <ChromeSheet
        label={t('translatorSettings')}
        title={t('translatorSettingsOpen')}
        openLabel={t('translatorSettingsOpen')}
        closeLabel={t('close')}
        icon={SETTINGS_ICON}
      >
        {({ close }) => (
          <div className="flex flex-col gap-stack-lg px-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
            {renderSettings(close)}
          </div>
        )}
      </ChromeSheet>
      <GlossaryDialog
        open={manageGlossaries}
        onOpenChange={setManageGlossaries}
        list={glossaries.data}
        failed={glossaries.failed}
        onChanged={glossaries.reload}
      />
    </>
  );
}

/** The title row of the settings card, beside the board and from the button alike. */
function CardHeader({ title, closeLabel, onClose }: { title: string; closeLabel: string; onClose: (() => void) | null }) {
  return (
    <div className="flex items-center justify-between gap-stack-sm">
      <h2 className="m-0 truncate text-[15px] font-medium text-on-surface">{title}</h2>
      {onClose ? (
        <IconAction label={closeLabel} onClick={onClose}>
          {CLOSE_ICON}
        </IconAction>
      ) : null}
    </div>
  );
}
