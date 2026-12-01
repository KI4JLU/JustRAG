import { useEffect, useId, useState, useSyncExternalStore } from 'react';
import {
  Alert,
  AlertDescription,
  Container,
  Grid,
  PageHeader,
  SegmentedControl,
  Spinner,
} from '@ki4jlu/design-system';
import { SlidersHorizontal, TriangleAlert } from 'lucide-react';
import { useIsMobile } from '../hooks/useIsMobile';
import { useAuth } from '../contexts/AuthContext';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { ChromeSheet } from '../components/shell/ChromeSheet';
import { detectLanguage, fetchSuggestions, rephraseText, translateText } from '../components/translator/api';
import { GlossaryDialog } from '../components/translator/GlossaryDialog';
import { defaultTarget } from '../components/translator/languages';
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
 * editable result side by side); beside it sit the settings of the mode (live editing, glossaries,
 * style). The state lives in the tab's session, so a reload keeps text and settings. Shown only
 * while the extension is switched on (`config.enabled`); a direct visit while it is off says so.
 */
export function TranslatorView({ api = API }: TranslatorViewProps) {
  const { t } = useTheme();
  const { status, config } = useTranslatorConfig();

  return (
    <AppChrome active="translator" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('translatorTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          <PageHeader title={t('translatorTitle')} description={t('translatorDescription')} />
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

/** The page's work area. Mounted once the config is known: the store starts from its default target. */
function TranslatorWorkspace({ config, api }: { config: TranslatorConfig; api: TranslatorApi }) {
  const { t } = useTheme();
  const { user } = useAuth();
  const id = useId();
  const glossaries = useGlossaries();
  const [manageGlossaries, setManageGlossaries] = useState(false);
  // On a phone the settings are the frame's sheet from the bottom edge, opened by its button at the
  // top right; from `md` up they sit beside the board.
  const isMobile = useIsMobile();

  // The stored session is the signed-in user's own: another one's is deleted, not shown.
  const [store] = useState(() => {
    const storage = sessionStore();
    const stored = readStoredSession(storage, user.id);
    return new TranslatorStore(api, parseSession(stored, defaultTarget(config)), storage, user.id);
  });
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

  return (
    <>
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
        className="self-start"
      />
      <Grid cols="aside" gap="lg">
        <TextBoard id={id} store={store} />
        {isMobile ? null : (
          <aside aria-label={t('translatorSettings')} className="flex flex-col gap-stack-lg">
            {renderSettings()}
          </aside>
        )}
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
