import { useMemo } from 'react';
import type { WaveformPlayerLabels } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/** The design system player's texts in the user's language (the player's own are German). */
export function usePlayerLabels(): Partial<WaveformPlayerLabels> {
  const { t } = useTheme();
  return useMemo(
    () => ({
      play: t('transcriptionPlayerPlay'),
      pause: t('transcriptionPlayerPause'),
      seek: (name: string) => t('transcriptionPlayerSeek').replace('{name}', name),
      seekUnnamed: t('transcriptionPlayerSeekUnnamed'),
      time: (current: string, total: string) =>
        t('transcriptionPlayerTime').replace('{current}', current).replace('{total}', total),
      waveformUnavailable: t('transcriptionPlayerNoWaveform'),
      regionStart: t('transcriptionPlayerRegionStart'),
      regionEnd: t('transcriptionPlayerRegionEnd'),
    }),
    [t],
  );
}
