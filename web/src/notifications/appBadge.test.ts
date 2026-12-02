import { describe, expect, it, vi } from 'vitest';
import { applyAppBadge, titleWithCount } from './appBadge';

/* Oracle: Atlas#214 — „(n) …" in the title, the Badging API with the count,
 * no number for announcements alone, everything cleared at 0. */

describe('titleWithCount', () => {
  it('adds, replaces and removes the prefix', () => {
    expect(titleWithCount('JLU Atlas', 3)).toBe('(3) JLU Atlas');
    expect(titleWithCount('(3) JLU Atlas', 120)).toBe('(99+) JLU Atlas');
    expect(titleWithCount('(99+) JLU Atlas', 0)).toBe('JLU Atlas');
  });
});

describe('applyAppBadge', () => {
  const nav = () => ({ setAppBadge: vi.fn(() => Promise.resolve()), clearAppBadge: vi.fn(() => Promise.resolve()) });

  it('sets the count, a bare badge for announcements, clears at 0', () => {
    const a = nav();
    applyAppBadge({ count: 4, announcements: 1 }, a);
    expect(a.setAppBadge).toHaveBeenCalledWith(4);
    const b = nav();
    applyAppBadge({ count: 0, announcements: 1 }, b);
    expect(b.setAppBadge).toHaveBeenCalledWith();
    const c = nav();
    applyAppBadge({ count: 0, announcements: 0 }, c);
    expect(c.clearAppBadge).toHaveBeenCalled();
  });

  it('does nothing where the API is missing', () => {
    expect(() => applyAppBadge({ count: 2, announcements: 0 }, {})).not.toThrow();
  });
});
