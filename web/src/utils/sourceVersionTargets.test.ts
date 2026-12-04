import { describe, it, expect } from 'vitest';
import { sourceVersionTargets } from './sourceVersionTargets';

const XLSX = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';

describe('sourceVersionTargets', () => {
  it('opens and downloads the cited copy while it is current or its version unknown', () => {
    for (const v of [null, { state: 'current' as const }]) {
      const t = sourceVersionTargets(v, 'f', 'a.pdf');
      expect(t.preview?.id).toBe('f');
      expect(t.download?.id).toBe('f');
      expect(t.notice).toBeUndefined();
    }
  });

  // A retained spreadsheet: its tables went with the copy, its bytes did not.
  it('previews a retained spreadsheet through the new copy, but downloads the old workbook', () => {
    const t = sourceVersionTargets({ state: 'replaced', oldVersion: true, replacedBy: 'n', replacedByName: 'b.xlsx' }, 'f', 'a.xlsx', XLSX);
    expect(t.preview).toEqual({ id: 'n', name: 'b.xlsx', type: undefined, redirected: true });
    expect(t.download).toEqual({ id: 'f', name: 'a.xlsx', type: XLSX, redirected: false });
  });

  it('still downloads a retained spreadsheet when no newer copy is left', () => {
    const t = sourceVersionTargets({ state: 'replaced', oldVersion: true }, 'f', 'a.xlsx', XLSX);
    expect(t.preview).toBeUndefined();
    expect(t.download?.id).toBe('f');
  });

  it('names nothing when neither the old version nor a newer copy is left', () => {
    expect(sourceVersionTargets({ state: 'replaced', oldVersion: false }, 'f', 'a.pdf')).toEqual({ notice: 'sourceVersionGone' });
    expect(sourceVersionTargets({ state: 'gone' }, 'f', 'a.pdf')).toEqual({ notice: 'sourceVersionGone' });
  });
});
