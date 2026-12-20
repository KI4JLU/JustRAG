import { describe, expect, it } from 'vitest';
import { translations } from '../i18n/translations';
import type { AppNotification } from './api';
import { CHANGELOG_ENTRIES } from '../changelog/entries';
import {
  bellLabel, dayGroupLabel, groupByDay, notificationCopy, pageTime, popoverTime, safeLink,
} from './notificationCopy';

/* Oracle: the API contract's table of types and data keys
 * (docs/api-contracts/notifications.md) and the German strings in
 * translations.notifications.ts, filled in by hand below. */

const DE = Object.fromEntries(Object.entries(translations).map(([k, v]) => [k, (v as { de: string }).de]));
const t = (k: string) => DE[k] ?? k;

const n = (over: Partial<AppNotification>): AppNotification => ({
  id: 'n1', type: 'kb_updated', category: 'topics', createdAt: '2026-11-29T10:00:00Z', data: {}, ...over,
});

describe('notificationCopy', () => {
  it('feedback_received: coalesced count, opens the topic settings on Feedback', () => {
    const c = notificationCopy(n({ type: 'feedback_received', kbId: 'kb1', data: { kbTitle: 'Plone', count: 3 } }), t);
    expect(c.title).toBe('3 neue Rückmeldungen zu „Plone“');
    expect(c.action?.target).toEqual({ kind: 'open-topic-settings', kbId: 'kb1', section: 'feedback' });
  });

  it('feedback_resolved shows the owner\'s note', () => {
    const c = notificationCopy(n({ type: 'feedback_resolved', kbId: 'kb1', data: { kbTitle: 'Plone', note: 'Danke!' } }), t);
    expect(c.title).toBe('Deine Rückmeldung zu „Plone“ wurde bearbeitet');
    expect(c.body).toBe('„Danke!“');
  });

  // Oracle: the reminder leads to a rating form even when the chat's card
  // would not show yet (it asks only after three chats).
  it('rating_requested opens the rating dialog for the topic', () => {
    const c = notificationCopy(n({ type: 'rating_requested', kbId: 'kb1', data: { kbTitle: 'Plone' } }), t);
    expect(c.title).toBe('Wie hilfreich ist „Plone“?');
    expect(c.action?.label).toBe('Jetzt bewerten');
    expect(c.action?.target).toEqual({ kind: 'rate-topic', kbId: 'kb1', kbName: 'Plone' });
  });

  it('publication_proposed opens the admin queue', () => {
    const c = notificationCopy(n({ type: 'publication_proposed', kbId: 'kb1', actor: { id: 'u', name: 'Anna' }, data: { kbTitle: 'Plone' } }), t);
    expect(c.title).toBe('Neuer Vorschlag: „Plone“');
    expect(c.body).toBe('Anna schlägt das Thema zur Veröffentlichung vor.');
    expect(c.action?.target).toEqual({ kind: 'open-admin', section: 'approvals' });
  });

  it('publication_review_requested names the deadline as a date', () => {
    const c = notificationCopy(n({ type: 'publication_review_requested', kbId: 'kb1', data: { kbTitle: 'Plone', dueAt: '2026-12-17T22:59:59Z' } }), t);
    expect(c.body).toBe('Teste das Thema und gib eine Empfehlung ab. Lesezugriff bis 17.12.2026.');
  });

  it('publication_declined carries the reason and opens Veröffentlichung', () => {
    const c = notificationCopy(n({ type: 'publication_declined', kbId: 'kb1', data: { kbTitle: 'Plone', reason: 'Quellen veraltet' } }), t);
    expect(c.body).toBe('Begründung: Quellen veraltet');
    expect(c.action?.target).toEqual({ kind: 'open-topic-settings', kbId: 'kb1', section: 'publication' });
  });

  it('kb_updated: title, plural body, „Thema öffnen“', () => {
    const c = notificationCopy(n({ kbId: 'kb1', data: { kbTitle: 'Discovery Test', count: 2 } }), t);
    expect(c.title).toBe('„Discovery Test“ wurde aktualisiert');
    expect(c.body).toBe('2 neue oder geänderte Dokumente in einem deiner Themen.');
    expect(c.action).toEqual({ label: 'Thema öffnen', target: { kind: 'open-topic', kbId: 'kb1' } });
  });

  it('source_updated names the source kind and the count', () => {
    const c = notificationCopy(n({
      type: 'source_updated', data: { kbTitle: 'HRZ', sourceName: 'HRZ-News', sourceType: 'rss', count: 4 },
    }), t);
    expect(c.title).toBe('RSS-Feed „HRZ-News“: 4 neue Einträge');
    expect(c.body).toBe('Neu in der Quelle des Themas „HRZ“.');
  });

  it('kb_shared with and without an actor, body by role', () => {
    const withActor = notificationCopy(n({
      type: 'kb_shared', category: 'shares', actor: { id: 'u', name: 'M. Becker' }, data: { kbTitle: 'Zeiterfassung HRZ', role: 'view' },
    }), t);
    expect(withActor.title).toBe('M. Becker hat das Thema „Zeiterfassung HRZ“ mit dir geteilt');
    expect(withActor.body).toBe(DE.notifKbSharedView);
    const system = notificationCopy(n({ type: 'kb_shared', category: 'shares', data: { kbTitle: 'X', role: 'admin' } }), t);
    expect(system.title).toBe('Das Thema „X“ wurde mit dir geteilt');
    expect(system.body).toBe(DE.notifKbSharedAdmin);
  });

  it('kb_role_changed: new role in the title, what it allows, „Thema öffnen“', () => {
    const up = notificationCopy(n({
      type: 'kb_role_changed', category: 'shares', kbId: 'kb1', actor: { id: 'u', name: 'M. Becker' },
      data: { kbTitle: 'HRZ', role: 'admin', previousRole: 'view' },
    }), t);
    expect(up.title).toBe('M. Becker hat deine Rolle in „HRZ“ auf „Verwalten“ geändert');
    expect(up.body).toBe(DE.notifKbSharedAdmin);
    expect(up.action?.target).toEqual({ kind: 'open-topic', kbId: 'kb1' });
  });

  it('kb_role_changed to or from owner: a handover, not „Verwalten“ again', () => {
    const to = notificationCopy(n({
      type: 'kb_role_changed', category: 'shares', kbId: 'kb1', actor: { id: 'u', name: 'M. Becker' },
      data: { kbTitle: 'X', role: 'owner', previousRole: 'admin' },
    }), t);
    expect(to.title).toBe('M. Becker hat dir den Besitz von „X“ übertragen');
    expect(to.body).toBeUndefined();
    expect(to.action?.target).toEqual({ kind: 'open-topic', kbId: 'kb1' });
    const toNoActor = notificationCopy(n({ type: 'kb_role_changed', category: 'shares', data: { kbTitle: 'X', role: 'owner' } }), t);
    expect(toNoActor.title).toBe('Du besitzt jetzt „X“');
    const away = notificationCopy(n({
      type: 'kb_role_changed', category: 'shares', actor: { id: 'u', name: 'M. Becker' },
      data: { kbTitle: 'X', role: 'admin', previousRole: 'owner' },
    }), t);
    expect(away.title).toBe('M. Becker hat den Besitz von „X“ einer anderen Person übertragen');
    expect(away.body).toBe(DE.notifKbHandedAwayBody);
    const awayNoActor = notificationCopy(n({ type: 'kb_role_changed', category: 'shares', data: { kbTitle: 'X', role: 'admin', previousRole: 'owner' } }), t);
    expect(awayNoActor.title).toBe('Der Besitz von „X“ wurde einer anderen Person übertragen');
    expect(awayNoActor.body).toBe(DE.notifKbHandedAwayBody);
  });

  it('kb_role_changed handover in English', () => {
    const EN = Object.fromEntries(Object.entries(translations).map(([k, v]) => [k, (v as { en: string }).en]));
    const en = (k: string) => EN[k] ?? k;
    const to = notificationCopy(n({
      type: 'kb_role_changed', category: 'shares', actor: { id: 'u', name: 'M. Becker' },
      data: { kbTitle: 'X', role: 'owner', previousRole: 'admin' },
    }), en);
    expect(to.title).toBe('M. Becker transferred ownership of “X” to you');
    const away = notificationCopy(n({ type: 'kb_role_changed', category: 'shares', data: { kbTitle: 'X', role: 'admin', previousRole: 'owner' } }), en);
    expect(away.title).toBe('Ownership of “X” was transferred to someone else');
    expect(away.body).toBe('You keep the “Manage” role.');
    const note = notificationCopy(n({ type: 'feedback_resolved', kbId: 'kb1', data: { kbTitle: 'Plone', note: 'Thanks!' } }), en);
    expect(note.body).toBe('“Thanks!”');
  });

  it('kb_removed: who removed you, no action (the topic is out of reach)', () => {
    const withActor = notificationCopy(n({
      type: 'kb_removed', category: 'shares', actor: { id: 'u', name: 'M. Becker' }, data: { kbTitle: 'Altdaten' },
    }), t);
    expect(withActor.title).toBe('M. Becker hat dich aus dem Thema „Altdaten“ entfernt');
    expect(withActor.body).toBe(DE.notifKbRemovedBody);
    expect(withActor.action).toBeUndefined();
    const system = notificationCopy(n({ type: 'kb_removed', category: 'shares', data: { kbTitle: 'X' } }), t);
    expect(system.title).toBe('Du wurdest aus dem Thema „X“ entfernt');
  });

  it('chat_shared renders although it has no producer yet, with „Chat öffnen“', () => {
    const c = notificationCopy(n({
      type: 'chat_shared', category: 'shares', chatId: 'c1', actor: { id: 'u', name: 'J. Sommer' }, data: { chatTitle: 'Seriennummer' },
    }), t);
    expect(c.title).toBe('J. Sommer hat einen Chat mit dir geteilt');
    expect(c.body).toBe('„Seriennummer“');
    expect(c.action).toEqual({ label: 'Chat öffnen', target: { kind: 'open-chat', chatId: 'c1' } });
  });

  it('ingest_completed names the file only while count is 1', () => {
    expect(notificationCopy(n({ type: 'ingest_completed', category: 'processing', data: { count: 1, fileName: 'a.pdf' } }), t).title)
      .toBe('„a.pdf“ verarbeitet');
    expect(notificationCopy(n({ type: 'ingest_completed', category: 'processing', data: { kbTitle: 'S', count: 12 } }), t).title)
      .toBe('„S“: 12 Dateien verarbeitet');
  });

  it('ingest_failed: reason when given, „Datei ersetzen“ with topic and file', () => {
    const c = notificationCopy(n({
      type: 'ingest_failed', category: 'processing', kbId: 'kb1', fileId: 'f1', data: { kbTitle: 'S', fileName: 'TV-H.pdf', reason: 'encrypted' },
    }), t);
    expect(c.title).toBe('TV-H.pdf konnte nicht verarbeitet werden');
    expect(c.body).toBe(`Grund: encrypted ${DE.notifIngestFailedBody}`);
    expect(c.action).toEqual({ label: 'Thema öffnen', target: { kind: 'open-topic', kbId: 'kb1' } });
    expect(notificationCopy(n({ type: 'ingest_failed', category: 'processing', data: {} }), t).body).toBe(DE.notifIngestFailedBody);
  });

  it('renders generic text when file name, reason, file id or source name are left out', () => {
    const failed = notificationCopy(n({ type: 'ingest_failed', category: 'processing', kbId: 'kb1', data: { kbTitle: 'Secanda' } }), t);
    expect(failed.title).toBe('Eine Datei in „Secanda“ konnte nicht verarbeitet werden');
    expect(failed.body).toBe(DE.notifIngestFailedBody);
    expect(failed.action).toEqual({ label: 'Thema öffnen', target: { kind: 'open-topic', kbId: 'kb1' } });
    expect(notificationCopy(n({ type: 'ingest_completed', category: 'processing', data: { kbTitle: 'Secanda', count: 3 } }), t).title)
      .toBe('„Secanda“: 3 Dateien verarbeitet');
    expect(notificationCopy(n({ type: 'ingest_completed', category: 'processing', data: { kbTitle: 'Secanda', count: 1 } }), t).title)
      .toBe('„Secanda“: 1 Datei verarbeitet');
    expect(notificationCopy(n({ type: 'source_updated', data: { kbTitle: 'HRZ', sourceType: 'git', count: 2 } }), t).title)
      .toBe('Git-Repository: 2 neue Einträge');
  });

  it('announcement: title or text, a safe link only', () => {
    const c = notificationCopy(n({
      type: 'announcement', category: 'announcements',
      data: { title: 'Wartung', text: 'Am 24.11.', tone: 'info', linkUrl: 'https://example.org/x', linkLabel: 'Mehr' },
    }), t);
    expect(c).toMatchObject({ title: 'Wartung', body: 'Am 24.11.', action: { label: 'Mehr' } });
    const unsafe = notificationCopy(n({ type: 'announcement', category: 'announcements', data: { text: 'Hi', linkUrl: 'javascript:alert(1)' } }), t);
    expect(unsafe.title).toBe('Hi');
    expect(unsafe.action).toBeUndefined();
  });

  it('release names the app and the version', () => {
    expect(notificationCopy(n({ type: 'release', category: 'announcements', data: { version: 'v26.12.1' } }), t, 'Atlas').title)
      .toBe('Neu in Atlas: Version v26.12.1');
  });

  it('a release with notes shows its headline and opens its changelog entry', () => {
    // ORACLE: changelog/entries.ts — the entry for the version.
    const entry = CHANGELOG_ENTRIES[0];
    const copy = notificationCopy(n({ type: 'release', category: 'announcements', data: { version: entry.version } }), t, 'Atlas', 'de');
    expect(copy.body).toBe(entry.title.de);
    expect(copy.action?.target).toEqual({ kind: 'open-changelog', version: entry.version });
    expect(notificationCopy(n({ type: 'release', category: 'announcements', data: { version: entry.version } }), t, 'Atlas', 'en').body)
      .toBe(entry.title.en);
  });

  it('a release without notes keeps the generic body and opens the changelog top', () => {
    const copy = notificationCopy(n({ type: 'release', category: 'announcements', data: { version: 'v1.0.0' } }), t, 'Atlas');
    expect(copy.body).toBe(DE.notifReleaseBody);
    expect(copy.action?.target).toEqual({ kind: 'open-changelog', version: undefined });
  });

  it('an unknown type falls back to a neutral title', () => {
    expect(notificationCopy(n({ type: 'future_type' }), t).title).toBe(DE.notifUnknownTitle);
  });
});

describe('safeLink', () => {
  it('keeps http(s) and same-origin paths, drops the rest', () => {
    expect(safeLink('https://a.de/x')).toBe('https://a.de/x');
    expect(safeLink('/notes')).toBe('/notes');
    expect(safeLink('mailto:ki@uni-giessen.de')).toBe('mailto:ki@uni-giessen.de');
    expect(safeLink('/\\evil.org')).toBeUndefined();
    expect(safeLink('//evil.org')).toBeUndefined();
    expect(safeLink('data:text/html,x')).toBeUndefined();
  });
});

describe('bellLabel', () => {
  it('names the count, the announcements, or neither', () => {
    expect(bellLabel(t, 3, 0)).toBe('Benachrichtigungen, 3 ungelesen');
    expect(bellLabel(t, 120, 0)).toBe('Benachrichtigungen, 99+ ungelesen');
    expect(bellLabel(t, 0, 2)).toBe(DE.notifBellAnnouncements);
    expect(bellLabel(t, 0, 0)).toBe('Benachrichtigungen');
  });
});

describe('dates', () => {
  const now = new Date(2026, 10, 29, 12, 0);
  const iso = (d: number, h: number, m = 0) => new Date(2026, 10, d, h, m).toISOString();

  it('groups by local day, today first: Heute, Gestern, a date', () => {
    const items = [n({ id: 'a', createdAt: iso(29, 11) }), n({ id: 'b', createdAt: iso(28, 16) }), n({ id: 'c', createdAt: iso(17, 8) })];
    const groups = groupByDay(items, (i) => dayGroupLabel(i, t, 'de', now), now);
    expect(groups.map((g) => g.label)).toEqual(['Heute', 'Gestern', '17. November 2026']);
    expect(groups.map((g) => g.items.map((x) => x.id))).toEqual([['a'], ['b'], ['c']]);
  });

  it('page: relative today, the clock before; popover: relative, gestern, a short date', () => {
    expect(pageTime(iso(29, 11, 48), 'de', now)).toBe('vor 12 Min.');
    expect(pageTime(iso(28, 16, 42), 'de', now)).toBe('16:42');
    expect(popoverTime(iso(28, 16), t, 'de', now)).toBe('gestern');
    expect(popoverTime(iso(17, 8), t, 'de', now)).toBe('17. Nov.');
  });
});
