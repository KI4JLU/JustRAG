import { useState, useEffect, type MouseEvent } from 'react';
import DOMPurify from 'dompurify';
import { Container, PageHeader, Spinner } from '@ki4jlu/design-system';
import { useRouter } from '@tanstack/react-router';
import { useTheme } from '../contexts/ThemeContext';
import { useToast } from '../contexts/ToastContext';
import type { Language } from '../i18n/translations';
import { appNameFrom, appNameText } from '../utils/appName';
import { renameDefaultAppName } from '../utils/appNameShell';
import { AppLogo } from '../components/shell/AppLogo';
import { useAppNavigate } from '../routing/navigation';
import { isPlainClick } from '../routing/legal';

import type { LegalPageType } from '../routing/legal';

export type { LegalPageType };

interface LegalPageProps {
  page: LegalPageType;
  /** The documents name the service by the default app name; the configured one replaces it. */
  siteConfigs?: Record<string, string> | null;
}

const titleKeys: Record<LegalPageType, string> = {
  terms: 'termsOfUseTitle',
  privacy: 'privacyPolicyTitle',
  accessibility: 'accessibilityTitle',
};

const htmlFiles: Record<LegalPageType, Record<Language, string>> = {
  terms: { de: '/legal/terms-de.html', en: '/legal/terms-en.html' },
  privacy: { de: '/legal/privacy-de.html', en: '/legal/privacy-en.html' },
  accessibility: { de: '/legal/accessibility-de.html', en: '/legal/accessibility-en.html' },
};

export function LegalPage({ page, siteConfigs }: LegalPageProps) {
  const appName = appNameText(appNameFrom(siteConfigs));
  const { t, language } = useTheme();
  const toast = useToast();
  const navigateTo = useAppNavigate();
  const homeHref = useRouter().buildLocation({ to: '/' }).href;
  // Loaded content is keyed by page+language; `loading` is derived during
  // render (no synchronous setState in the effect — state only changes in the
  // fetch continuations).
  const [loaded, setLoaded] = useState<{ key: string; html: string } | null>(null);
  const contentKey = `${page}:${language}`;
  const loading = loaded?.key !== contentKey;
  const html = loaded?.key === contentKey ? loaded.html : '';

  useEffect(() => {
    let cancelled = false;
    const key = `${page}:${language}`;
    fetch(htmlFiles[page][language])
      .then(res => res.text())
      .then(text => { if (!cancelled) setLoaded({ key, html: text }); })
      .catch(() => {
        if (cancelled) return;
        setLoaded({ key, html: '' });
        toast.error(t('pageLoadError'));
      });
    return () => { cancelled = true; };
  }, [page, language, t, toast]);

  /* -------------------------------------------------------------------------
   * Shell: `Container` + `PageHeader` — the design system's PAGE shape (card
   * KI-750). This replaces `AuthLayout`, which Stage 4a (KI-693) had picked
   * and which the developer rejected five times running.
   *
   * WHY THE TEMPLATE WAS WRONG, measured on the running dev server at a
   * 1600px viewport (walking getComputedStyle up from the <h1>, full chain on
   * KI-750): `AuthLayout` produced
   *
   *   div  flex flex-col gap-1.5 p-6 text-center                      670px
   *   div  rounded-xl border … bg-surface-container-lowest            672px
   *   div  flex flex-col gap-stack-lg w-full max-w-2xl   max-width:   672px
   *   div  flex min-h-dvh … items-center justify-center              1600px
   *
   * i.e. three credential-entry shapes, none of them reachable by changing a
   * width: the document sat INSIDE a Card, its title was `text-center`, and
   * the whole thing was vertically centred in the viewport. That is what
   * "a small mobile-styled container instead of a full page view" described,
   * and it is why KI-743's correct 448 -> 672px widening did not fix it.
   * Widening a card cannot make it a page.
   *
   * THE WIDTH. `size="content"` is 1000px
   * (`--max-width-container-content`) — the same 1000px as
   * `.home-view__grid--main` (HomeView.css:246), which is the width the
   * developer asked these pages to match. It is a NAMED size, shipped by the
   * design system in v0.25.0 (card KI-751) precisely so this call site does
   * not need `className="max-w-[1000px]"`: KI-711 records that
   * `layout-only-classname` structurally cannot see arbitrary values on
   * composition components like `Container`, so an override here would have
   * passed lint silently. The size scale names a ROLE, not a step —
   * `page` (1440px) / `content` (1000px) / `reading` (672px).
   *
   * THE HEADING. `PageHeader` renders a real heading element (level 1 by
   * default), so the hand-rolled `<h1 className="m-0 text-headline-md …">`
   * that `AuthLayout`'s `div`-based `CardTitle` forced on every call site is
   * gone, and so is the `m-0` that neutralised index.css's
   * `@layer base { h1 { margin: revert } }` — v0.24.0 put that inside the
   * component. This page therefore owns THE page's only `<h1>`, and the six
   * documents under public/legal/ start at `<h2>` (card KI-726, done in the
   * same change: with a real PageHeader the two headings would sit adjacent
   * and the page would ship visibly broken).
   *
   * THE WAY HOME is `PageHeader`'s `home`: the app's logo above the title,
   * linking to `/` — the login signed out, the app signed in. The same link
   * however the page was reached (footer, login, a shared URL), so it names
   * the app, not a parent page. The header holds the title only.
   *
   * `<main>` stays the landmark and now carries the page ground
   * (`min-h-dvh bg-surface text-on-surface`) that `AuthLayout`'s root used to
   * supply; `Container` brings the horizontal page margins
   * (`px-gutter md:px-margin-page`) and the call site adds the matching
   * vertical ones — the same combination `DashboardLayout` uses internally,
   * so the legal routes are laid out like every other page of this app.
   * ----------------------------------------------------------------------- */
  return (
    <main className="min-h-dvh bg-surface text-on-surface">
      <Container size="content" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
        <PageHeader
          title={t(titleKeys[page])}
          home={{
            logo: <AppLogo siteConfigs={siteConfigs} size="xl" />,
            label: t('goToApp').replace('{name}', appName),
            href: homeHref,
            onClick: (e: MouseEvent<HTMLAnchorElement>) => {
              if (!isPlainClick(e)) return;
              e.preventDefault();
              navigateTo({ view: 'my-topics' });
            },
          }}
        />

        {loading ? (
          <div className="flex justify-center py-stack-lg">
            <Spinner size="lg" label={t('loading')} />
          </div>
        ) : (
          <div
            className="content-fade-in text-body-base text-on-surface-variant"
            dangerouslySetInnerHTML={{ __html: DOMPurify.sanitize(renameDefaultAppName(html, appName)) }}
          />
        )}
      </Container>
    </main>
  );
}
