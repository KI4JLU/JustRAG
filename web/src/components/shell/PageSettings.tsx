import { useContext, useRef, useState, type ReactNode } from 'react';
import {
  Card,
  Grid,
  IconAction,
  InlineCitationCard,
  InlineCitationCardBody,
  InlineCitationCardTrigger,
  PageToolbar,
} from '@ki4jlu/design-system';
import { SlidersHorizontal, XIcon } from 'lucide-react';
import { useIsMobile } from '../../hooks/useIsMobile';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { ChromeSheet } from './ChromeSheet';
import { ChromeSheetContext } from './chromeSheetContext';

/** The button of the settings sheet on a phone. A constant: the frame keeps it while the sheet is open. */
const SHEET_ICON = <SlidersHorizontal aria-hidden="true" />;
const BUTTON_ICON = <SlidersHorizontal aria-hidden="true" className="size-4" />;
const CLOSE_ICON = <XIcon aria-hidden="true" className="size-4" />;

/** From here the settings are a column beside the work (it keeps its width); below, a card. */
const WIDE_QUERY = '(min-width: 1280px)';

export interface PageSettingsProps {
  /** The page's work area; it takes the room the settings column leaves. */
  children: ReactNode;
  /** The settings' content. `close` is given where the settings lie over the page (the sheet, the card): call it to close them. */
  settings: (close?: () => void) => ReactNode;
  /** Title of the settings card and the sheet, and name of the button while they are closed. */
  title: string;
  /** Accessible name of the column, the card and the sheet. */
  label: string;
  /** Name of the close buttons. */
  closeLabel: string;
}

/**
 * A page's settings as the translator page shows them, so every page with settings does the same.
 * The page's work sits in the main column; the settings are one button in the page's toolbar row:
 * a column beside the work on a wide screen (the button shows and hides it, open to start with), a
 * card from the button on a medium one (the chat's sources card: hover rests, a click or Enter
 * pins it), and below `md` the frame's sheet from the bottom edge, opened by the frame's own
 * button at the top right (`ChromeSheet`). Where there is no frame (a story, a test) the column is
 * always there and there is no button.
 */
export function PageSettings({ children, settings, title, label, closeLabel }: PageSettingsProps) {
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

  const closeColumn = (): void => {
    setColumnShown(false);
    // The close button goes with the column: focus returns to the button that shows it.
    toggleRef.current?.focus();
  };

  // The button of a frame on a screen with room; on a phone the frame has its own, in its bar.
  const toggle =
    !framed || isMobile ? null : column ? (
      <IconAction
        ref={toggleRef}
        label={title}
        aria-pressed={columnShown}
        onClick={() => setColumnShown((shown) => !shown)}
      >
        {BUTTON_ICON}
      </IconAction>
    ) : (
      <InlineCitationCard open={cardOpen} onOpenChange={setCardOpen}>
        <InlineCitationCardTrigger asChild>
          <IconAction label={title}>{BUTTON_ICON}</IconAction>
        </InlineCitationCardTrigger>
        <InlineCitationCardBody
          align="end"
          aria-label={label}
          // Long settings scroll in the card, which stays on the screen.
          className="flex max-h-(--radix-popover-content-available-height) w-80 flex-col gap-stack-lg overflow-y-auto p-4"
        >
          <CardHeader title={title} closeLabel={closeLabel} onClose={() => setCardOpen(false)} />
          {settings(() => setCardOpen(false))}
        </InlineCitationCardBody>
      </InlineCitationCard>
    );

  return (
    <>
      <PageToolbar actions={toggle} />
      <Grid cols={column && columnOpen ? 'aside' : 1} gap="lg">
        {children}
        {column && columnOpen ? (
          // The same card as the one from the button on a medium screen, standing beside the work.
          <aside aria-label={label} className="self-start">
            <Card className="flex flex-col gap-stack-lg p-4">
              <CardHeader title={title} closeLabel={closeLabel} onClose={framed ? closeColumn : null} />
              {settings()}
            </Card>
          </aside>
        ) : null}
      </Grid>
      <ChromeSheet label={label} title={title} openLabel={title} closeLabel={closeLabel} icon={SHEET_ICON}>
        {({ close }) => (
          <div className="flex flex-col gap-stack-lg px-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
            {settings(close)}
          </div>
        )}
      </ChromeSheet>
    </>
  );
}

/** The title row of the settings card, beside the work and from the button alike. */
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
