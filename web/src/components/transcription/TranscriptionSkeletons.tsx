import type { ReactNode } from 'react';
import { Card, CardStrip, Container, Separator, Skeleton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

/** Only screen readers hear that the page is loading; the skeleton itself is hidden from them. */
function LoadingStatus() {
  const { t } = useTheme();
  return (
    <span role="status" className="sr-only">
      {t('loading')}
    </span>
  );
}

/** The queue page while it loads: the empty page's drop area (the lg `FileDropzone`, 296px), one reading column wide. */
export function UploadSkeleton() {
  return (
    <>
      <LoadingStatus />
      <Container size="reading" aria-hidden="true">
        <Skeleton delay={200} className="h-74 w-full rounded-xl" />
      </Container>
    </>
  );
}

/**
 * One result while it loads, at the loaded view's own measures: the toolbar row (the tabs), and the card with its
 * title band, the player band and the first speaker blocks.
 */
export function ResultSkeleton({ back }: { back?: ReactNode }) {
  return (
    <div className="flex flex-col gap-stack-lg">
      <LoadingStatus />
      {back}
      <div aria-hidden="true" className="flex flex-col gap-stack-lg">
        <div className="flex flex-wrap items-center justify-end gap-stack-md">
          <Skeleton delay={200} className="h-11.5 w-50 rounded-xl" />
        </div>
        <Card className="overflow-hidden">
          <CardStrip>
            <Skeleton delay={200} className="h-4 w-24" />
          </CardStrip>
          <CardStrip tone="raised" size="sm">
            <Skeleton delay={200} className="h-19 w-full" />
          </CardStrip>
          <div className="flex flex-col gap-2 p-4">
            {Array.from({ length: 3 }, (_, i) => (
              <div key={i} className="flex gap-4 p-3">
                <Skeleton delay={200} className="size-8 shrink-0 rounded-full" />
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <Skeleton delay={200} className="h-4 w-32" />
                  <Skeleton delay={200} className="h-4 w-full" />
                  <Skeleton delay={200} className="h-4 w-4/5" />
                </div>
              </div>
            ))}
          </div>
        </Card>
      </div>
    </div>
  );
}

/**
 * „Sprecher anpassen“ while the voices are analysed (again): two voice cards at the form's own measures — the
 * dot, the name field and the trash on one row, a rule, the five sample chips and the plus — so the dialog does
 * not jump when the voices come. How many there will be is not known yet: two stand for „several“. The text a
 * screen reader hears says what is going on (`label`), not only that something loads.
 */
export function VoiceFormSkeleton({ label }: { label: string }) {
  return (
    <div aria-busy="true" className="flex flex-col gap-stack-md">
      <span role="status" className="sr-only">
        {label}
      </span>
      <ul aria-hidden="true" className="m-0 flex list-none flex-col gap-stack-md p-0">
        {Array.from({ length: 2 }, (_, voice) => (
          <li key={voice}>
            <Card className="flex flex-col gap-stack-md p-4">
              <div className="flex items-center gap-3">
                <Skeleton delay={200} className="size-9 shrink-0 rounded-full" />
                <Skeleton delay={200} className="h-10 min-w-0 flex-1 rounded-[var(--ui-radius-control)]" />
                <Skeleton delay={200} className="size-8 shrink-0 rounded-[var(--ui-radius-control)]" />
              </div>
              <Separator />
              <div className="flex flex-wrap items-center gap-2">
                {Array.from({ length: 5 }, (_unused, chip) => (
                  <Skeleton key={chip} delay={200} className="h-8 min-w-24 flex-1 rounded-[var(--ui-radius-control)]" />
                ))}
                <Skeleton delay={200} className="size-8 shrink-0 rounded-[var(--ui-radius-control)]" />
              </div>
            </Card>
          </li>
        ))}
      </ul>
    </div>
  );
}
