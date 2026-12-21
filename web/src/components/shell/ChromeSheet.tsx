import { useContext, useEffect, useMemo, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { ChromeSheetContext, type ChromeSheetConfig } from './chromeSheetContext';

export interface ChromeSheetProps extends ChromeSheetConfig {
  /** Shown in the sheet while it is open; the page shows its own layout otherwise. */
  children: (control: { close: () => void }) => ReactNode;
}

/**
 * A page's settings as the frame's sheet from the bottom edge on a phone, opened by the button at
 * the top right, like the chat's sources (`wide`: on a wide screen too, as the card there). The frame owns the button and the sheet; this puts the
 * page's content into it while it is on screen, and renders nothing elsewhere (a wide screen, a
 * story with no frame): the page then shows the same content in its own layout.
 */
export function ChromeSheet({ label, title, openLabel, closeLabel, icon, wide, open, onOpenChange, children }: ChromeSheetProps) {
  const frame = useContext(ChromeSheetContext);
  const register = frame?.register;
  const config = useMemo<ChromeSheetConfig>(
    () => ({ label, title, openLabel, closeLabel, icon, wide, open, onOpenChange }),
    [label, title, openLabel, closeLabel, icon, wide, open, onOpenChange],
  );
  useEffect(() => {
    register?.(config);
  }, [register, config]);
  // Only leaving the page unregisters; a changed config replaces the old one in place, so an open sheet stays open.
  useEffect(() => () => register?.(null), [register]);
  if (!frame?.slot) return null;
  return createPortal(children({ close: frame.close }), frame.slot);
}
