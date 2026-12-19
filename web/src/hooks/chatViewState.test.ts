import { describe, expect, it } from 'vitest';
import { readViewState } from './chatViewState';

// Oracle: the app iterates restored tabs and reads booleans; a malformed part
// (null tabs from an older server, wrong types) never reaches it.
describe('readViewState', () => {
  it('fills a panel without tabs and drops malformed parts', () => {
    expect(readViewState({ panel: { open: true, tabs: null }, detailsOpen: 'yes' }))
      .toEqual({ panel: { open: true, maximized: false, tabs: [], active: null } });
    expect(readViewState(null)).toEqual({});
    expect(readViewState({ panel: { tabs: ['a', 3], active: 'a', maximized: true }, detailsOpen: false }))
      .toEqual({ panel: { open: false, maximized: true, tabs: ['a'], active: 'a' }, detailsOpen: false });
  });
});
