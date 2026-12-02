import { useId } from 'react';
import { Checkbox, Label, PanelSection, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import {
  LANGUAGES,
  SPEAKER_COUNTS,
  type JobSettings,
  type SpeakerCount,
  type TranscriptionLanguage,
} from './types';

const LANGUAGE_KEYS: Record<TranscriptionLanguage, string> = {
  auto: 'transcriptionLanguageAuto',
  de: 'transcriptionLanguageDe',
  en: 'transcriptionLanguageEn',
};

const SPEAKER_KEYS: Record<SpeakerCount, string> = {
  auto: 'transcriptionSpeakersAuto',
  single: 'transcriptionSpeakersSingle',
  multi: 'transcriptionSpeakersMulti',
};

export interface UploadSettingsProps {
  settings: JobSettings;
  /** Whether the server offers the AI optimisation; without it the option is shown off and disabled. */
  correctionOffered: boolean;
  onChange: (patch: Partial<JobSettings>) => void;
}

/** What the files started next are transcribed with: the recording's language and its speakers. */
export function UploadSettings({ settings, correctionOffered, onChange }: UploadSettingsProps) {
  const { t } = useTheme();
  const languageId = useId();
  const speakersId = useId();
  const correctionId = useId();
  return (
    <PanelSection title={t('transcriptionSettingsTitle')}>
      <div className="flex flex-wrap gap-4">
        <div className="flex min-w-48 flex-1 flex-col gap-2">
          <Label htmlFor={languageId}>{t('transcriptionLanguage')}</Label>
          <Select value={settings.language} onValueChange={(value) => onChange({ language: value as TranscriptionLanguage })}>
            <SelectTrigger id={languageId} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {LANGUAGES.map((language) => (
                <SelectItem key={language} value={language}>{t(LANGUAGE_KEYS[language])}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="flex min-w-48 flex-1 flex-col gap-2">
          <Label htmlFor={speakersId}>{t('transcriptionSpeakers')}</Label>
          <Select value={settings.speakerCount} onValueChange={(value) => onChange({ speakerCount: value as SpeakerCount })}>
            <SelectTrigger id={speakersId} className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SPEAKER_COUNTS.map((count) => (
                <SelectItem key={count} value={count}>{t(SPEAKER_KEYS[count])}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      <div className="flex items-center gap-3">
        <Checkbox
          id={correctionId}
          checked={correctionOffered && settings.llmCorrection}
          disabled={!correctionOffered}
          onCheckedChange={(checked) => onChange({ llmCorrection: checked === true })}
        />
        <Label htmlFor={correctionId}>{t('transcriptionOptimizeSpeakers')}</Label>
      </div>
    </PanelSection>
  );
}
