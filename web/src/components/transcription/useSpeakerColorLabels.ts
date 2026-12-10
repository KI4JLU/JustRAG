import { useMemo } from 'react';
import type { SpeakerColorPickerProps } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/** The design system colour picker's texts in the user's language (the picker's own are German). */
export function useSpeakerColorLabels(): NonNullable<SpeakerColorPickerProps['labels']> {
  const { t } = useTheme();
  return useMemo(
    () => ({
      change: t('transcriptionColorChange'),
      palette: t('transcriptionColorPalette'),
      colors: {
        'category-1': t('transcriptionColorPink'),
        'category-2': t('transcriptionColorGreen'),
        'category-3': t('transcriptionColorLightGreen'),
        'category-4': t('transcriptionColorOrange'),
        'category-5': t('transcriptionColorYellow'),
        'category-6': t('transcriptionColorBlue'),
        'category-7': t('transcriptionColorSkyBlue'),
        'category-8': t('transcriptionColorViolet'),
        'category-9': t('transcriptionColorTurquoise'),
        brand: t('transcriptionColorDarkBlue'),
      },
    }),
    [t],
  );
}
