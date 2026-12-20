import { useId } from 'react';
import { Sparkles } from 'lucide-react';
import { Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SwitchRow } from '@ki4jlu/design-system';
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
  return (
    // The card around it (beside the list) carries the title. The fields keep the DS frame (a thin grey line) and take
    // their text size from here, as the DS asks: 14px, not the 16px of the page.
    <div className="flex flex-col gap-stack-md text-sm">
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-2">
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
        <div className="flex flex-col gap-2">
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
      {/* An on/off setting is a switch row, as on the translator page. */}
      <SwitchRow
        icon={<Sparkles />}
        label={t('transcriptionOptimizeSpeakers')}
        checked={correctionOffered && settings.llmCorrection}
        disabled={!correctionOffered}
        onCheckedChange={(checked) => onChange({ llmCorrection: checked })}
      />
    </div>
  );
}
