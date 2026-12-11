import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Button } from '@ki4jlu/design-system';
import type { ReactNode } from 'react';
import { ThemeProvider, useTheme } from '../contexts/ThemeContext';
import { AuthProvider } from '../contexts/AuthContext';
import type { User } from '../types';
import { SYSTEM_NOTICE_DISMISSED_KEY, SYSTEM_NOTICE_SEEN_KEY, useSystemNoticeBanner } from './useSystemNoticeBanner';

// The waiting-update state, set per test; the real one needs a service worker.
const appUpdate = vi.hoisted(() => ({ available: false, apply: vi.fn() }));
vi.mock('../contexts/AppUpdateContext', () => ({ useAppUpdate: () => appUpdate }));

// jsdom's localStorage is unusable on Node 25: an in-memory Storage per test.
function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

function Banner() {
  const { notice, status, statusPosition } = useSystemNoticeBanner();
  return (
    <>
      {notice && <div data-testid="notice-slot">{notice}</div>}
      {status && <div data-testid="status-slot" data-position={statusPosition}>{status}</div>}
    </>
  );
}

const USER = { id: 'u1', username: 'jamie', role: 'user' } as User;

function renderBanner(siteConfigs: Record<string, string>, controls?: ReactNode) {
  const tree = (configs: Record<string, string>) => (
    <ThemeProvider>
      <AuthProvider user={USER} token="t" logout={() => {}} siteConfigs={configs}>
        {controls}
        <Banner />
      </AuthProvider>
    </ThemeProvider>
  );
  const result = render(tree(siteConfigs));
  return { ...result, rerenderWith: (configs: Record<string, string>) => result.rerender(tree(configs)) };
}

const NOTICE = {
  system_notice_enabled: 'true',
  system_notice_text: 'Das Feature befindet sich gerade noch im Testbetrieb.',
  system_notice_tone: 'warning',
  system_notice_dismissible: 'true',
};

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
});
afterEach(() => {
  vi.unstubAllGlobals();
  appUpdate.available = false;
  appUpdate.apply.mockClear();
});

describe('useSystemNoticeBanner', () => {
  it('keeps the first-seen timestamp when switching to an English body without a headline', async () => {
    function LanguageSwitch() {
      const { setLanguage } = useTheme();
      return <Button onClick={() => setLanguage('en')}>English</Button>;
    }
    const bilingual = { ...NOTICE, system_notice_title: 'Wartung', system_notice_text_en: 'Service resumes on 3 December.' };
    const { rerenderWith } = renderBanner(bilingual, <LanguageSwitch />);
    const status = screen.getByRole('status');
    expect(status).toHaveTextContent('Wartung');
    expect(status).toHaveTextContent(NOTICE.system_notice_text);
    const firstSeen = status.querySelector('time')!.dateTime;

    await userEvent.click(screen.getByRole('button', { name: 'English' }));
    expect(status).toHaveTextContent('Service resumes on 3 December.');
    expect(status).not.toHaveTextContent('Wartung');
    const expected = new Intl.DateTimeFormat('en', {
      day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit',
    }).format(new Date(firstSeen));
    await waitFor(() => expect(status.querySelector('time')).toHaveTextContent(expected));
    expect(status.querySelector('time')).toHaveAttribute('datetime', firstSeen);

    rerenderWith({ ...bilingual, system_notice_title_en: 'Maintenance' });
    expect(status).toHaveTextContent('Maintenance');
    rerenderWith({ ...bilingual, system_notice_title_en: 'Maintenance', system_notice_text_en: '   ' });
    expect(status).not.toHaveTextContent('Maintenance');
    expect(status).toHaveTextContent('Wartung');
    expect(status).toHaveTextContent(NOTICE.system_notice_text);
  });

  it('renders nothing while the notice is off', () => {
    const { container } = renderBanner({ ...NOTICE, system_notice_enabled: 'false' });
    expect(container).toBeEmptyDOMElement();
  });

  // A system state is announced: politely when degraded, assertively only
  // for an outage (error tone).
  it('announces a warning as a status and an outage as an alert', () => {
    const { rerenderWith } = renderBanner(NOTICE);
    expect(screen.getByRole('status')).toHaveTextContent(NOTICE.system_notice_text);
    expect(screen.queryByRole('alert')).toBeNull();

    rerenderWith({ ...NOTICE, system_notice_tone: 'error' });
    expect(screen.getByRole('alert')).toHaveTextContent(NOTICE.system_notice_text);
    expect(screen.queryByRole('status')).toBeNull();
  });

  // Placement by severity: an outage is the full-width banner, everything
  // else the floating pill.
  it('puts an outage in the banner slot and other tones in the status slot', () => {
    const { rerenderWith } = renderBanner(NOTICE);
    expect(screen.getByTestId('status-slot')).toHaveTextContent(NOTICE.system_notice_text);
    expect(screen.queryByTestId('notice-slot')).toBeNull();

    rerenderWith({ ...NOTICE, system_notice_tone: 'error' });
    expect(screen.getByTestId('notice-slot')).toHaveTextContent(NOTICE.system_notice_text);
    expect(screen.queryByTestId('status-slot')).toBeNull();
  });

  // The admin's placement wins over the tone: any tone can be the banner,
  // an outage can be a toast. Oracle: the slot the alert lands in, its
  // position, and the DS layout it is drawn with.
  it('puts the notice where the admin placed it, whatever its tone', () => {
    const { rerenderWith } = renderBanner({ ...NOTICE, system_notice_placement: 'banner' });
    expect(screen.getByTestId('notice-slot')).toHaveTextContent(NOTICE.system_notice_text);
    expect(screen.getByRole('status')).toHaveAttribute('data-layout', 'banner');
    expect(screen.queryByTestId('status-slot')).toBeNull();

    rerenderWith({ ...NOTICE, system_notice_placement: 'toast' });
    expect(screen.getByTestId('status-slot')).toHaveAttribute('data-position', 'top-end');
    expect(screen.getByRole('status')).toHaveAttribute('data-layout', 'toast');
    expect(screen.queryByTestId('notice-slot')).toBeNull();

    rerenderWith({ ...NOTICE, system_notice_tone: 'error', system_notice_placement: 'inline' });
    expect(screen.getByTestId('status-slot')).toHaveAttribute('data-position', 'top');
    // Still announced as an outage: the role follows the tone, not the place.
    expect(screen.getByRole('alert')).toHaveAttribute('data-layout', 'pill');
  });

  it('shows the title before the text', () => {
    renderBanner({ ...NOTICE, system_notice_title: 'Hohe Auslastung' });
    const text = screen.getByRole('status').textContent ?? '';
    expect(text.indexOf('Hohe Auslastung')).toBeGreaterThanOrEqual(0);
    expect(text.indexOf('Hohe Auslastung')).toBeLessThan(text.indexOf(NOTICE.system_notice_text));
  });

  // Oracle: the card's <time> and the stored first sighting, which a reload
  // reads back, are the same moment.
  it('shows when this browser first showed the notice, and stores it for a reload', () => {
    renderBanner({ ...NOTICE, system_notice_title: 'Hohe Auslastung' });
    const shownAt = screen.getByRole('status').querySelector('time')!.getAttribute('dateTime')!;
    const stored = JSON.parse(localStorage.getItem(SYSTEM_NOTICE_SEEN_KEY) ?? '{}') as Record<string, number>;
    expect(Object.values(stored)).toContain(Date.parse(shownAt));
  });

  it('comes back when the admin edits the title', async () => {
    const { rerenderWith } = renderBanner({ ...NOTICE, system_notice_title: 'A' });
    await userEvent.click(screen.getByRole('button', { name: /schließen|close/i }));
    rerenderWith({ ...NOTICE, system_notice_title: 'B' });
    expect(screen.getByText('B')).toBeInTheDocument();
  });

  it('stays closed after a dismiss, also on the next mount', async () => {
    const { unmount } = renderBanner(NOTICE);
    await userEvent.click(screen.getByRole('button', { name: /schließen|close/i }));
    expect(screen.queryByText(NOTICE.system_notice_text)).toBeNull();
    expect(localStorage.getItem(SYSTEM_NOTICE_DISMISSED_KEY)).not.toBeNull();
    unmount();

    renderBanner(NOTICE);
    expect(screen.queryByText(NOTICE.system_notice_text)).toBeNull();
  });

  it('comes back when the admin edits the message', async () => {
    const { rerenderWith } = renderBanner(NOTICE);
    await userEvent.click(screen.getByRole('button', { name: /schließen|close/i }));
    rerenderWith({ ...NOTICE, system_notice_text: 'Wartung am Freitag ab 18 Uhr.' });
    expect(screen.getByText('Wartung am Freitag ab 18 Uhr.')).toBeInTheDocument();
  });

  it('has no close button when the notice is not dismissible', () => {
    renderBanner({ ...NOTICE, system_notice_dismissible: 'false' });
    expect(screen.getByText(NOTICE.system_notice_text)).toBeInTheDocument();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('opens an external link in a new tab and keeps an app path in place', () => {
    const { rerenderWith } = renderBanner({ ...NOTICE, system_notice_link_url: 'https://www.uni-giessen.de/wartung', system_notice_link_label: 'Details' });
    const external = screen.getByRole('link', { name: 'Details' });
    expect(external).toHaveAttribute('target', '_blank');
    expect(external).toHaveAttribute('rel', 'noopener noreferrer');

    rerenderWith({ ...NOTICE, system_notice_link_url: '/kb/abc', system_notice_link_label: '' });
    const internal = screen.getByRole('link');
    expect(internal).toHaveAttribute('href', '/kb/abc');
    expect(internal).not.toHaveAttribute('target');
    expect(internal.textContent).not.toBe('');
  });
});

describe('useSystemNoticeBanner: a waiting app update', () => {
  it('shows the update card in the top corner, with no notice set', async () => {
    appUpdate.available = true;
    renderBanner({});
    const slot = screen.getByTestId('status-slot');
    expect(slot).toHaveAttribute('data-position', 'top-end');
    expect(slot).toHaveTextContent(/neue Version|new version/i);
    expect(screen.queryByTestId('notice-slot')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: /neu laden|reload/i }));
    expect(appUpdate.apply).toHaveBeenCalledTimes(1);
  });

  // Obligatory: the only control is the one that switches.
  it('has no close button', () => {
    appUpdate.available = true;
    renderBanner({});
    expect(screen.getAllByRole('button')).toHaveLength(1);
  });

  it('leaves a system notice shown as a banner in the notice slot', () => {
    appUpdate.available = true;
    renderBanner({ ...NOTICE, system_notice_placement: 'banner' });
    expect(screen.getByTestId('notice-slot')).toHaveTextContent(NOTICE.system_notice_text);
    const slot = screen.getByTestId('status-slot');
    expect(slot).toHaveAttribute('data-position', 'top-end');
    expect(slot).toHaveTextContent(/neue Version|new version/i);
    expect(slot).not.toHaveTextContent(NOTICE.system_notice_text);
  });

  it.each(['inline', 'toast'])('takes a floating system notice (%s) into the corner, under the card', (placement) => {
    appUpdate.available = true;
    renderBanner({ ...NOTICE, system_notice_placement: placement });
    const slot = screen.getByTestId('status-slot');
    expect(slot).toHaveAttribute('data-position', 'top-end');
    const [first, second] = screen.getAllByRole('status');
    expect(first).toHaveTextContent(/neue Version|new version/i);
    expect(second).toHaveTextContent(NOTICE.system_notice_text);
    expect(slot).toContainElement(second);
  });

  it('stays after the system notice was closed', async () => {
    appUpdate.available = true;
    renderBanner(NOTICE);
    await userEvent.click(screen.getByRole('button', { name: /schließen|close/i }));
    expect(screen.getByTestId('status-slot')).toHaveTextContent(/neue Version|new version/i);
    expect(screen.queryByText(NOTICE.system_notice_text)).toBeNull();
  });
});
