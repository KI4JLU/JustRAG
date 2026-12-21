import { createContext, type ReactNode } from 'react';

/** What a page asks of the frame to show its settings on a phone: a top-right button and the sheet it opens. */
export interface ChromeSheetConfig {
  /** Accessible name of the sheet. */
  label: string;
  /** The sheet's visible title. */
  title: string;
  /** Names the button while the sheet is closed. */
  openLabel: string;
  /** Names the button while it is open, and the sheet's close button. */
  closeLabel: string;
  /** The button's icon. */
  icon: ReactNode;
  /** Also on a wide screen, as the card at the top right (the chat's details). Default: phone only. */
  wide?: boolean;
  /**
   * The wide card's open state, held by the page (the chat keeps it per chat). Omitted: the frame
   * holds it. A phone's sheet is always the frame's: it is a pane the user switches to.
   */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

export interface ChromeSheetContextValue {
  /** The page's settings, or `null` when it has none. */
  register: (config: ChromeSheetConfig | null) => void;
  /** The element the sheet's content goes into while the sheet is on screen, else `null`. */
  slot: HTMLElement | null;
  /** Close the sheet. */
  close: () => void;
}

/** `null` outside an `AppFrame` (a story, a test): nothing to register with. */
export const ChromeSheetContext = createContext<ChromeSheetContextValue | null>(null);
