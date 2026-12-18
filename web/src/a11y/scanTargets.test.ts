import { describe, it, expect } from 'vitest';
import { createAppRouter } from '../routing/routes';
import { EXCLUDED_ROUTES, PAGE_TARGETS } from './scanTargets';

/* The router's route table is the ORACLE: the scan list is checked against the
 * routes the app really registers, not against a copy of them kept here. */
const registered = Object.keys(createAppRouter({ rootComponent: () => null }).routesByPath).sort();

describe('page scan coverage', () => {
  it('every route is scanned or excluded with a reason', () => {
    const covered = new Set([...PAGE_TARGETS.map((t) => t.route), ...Object.keys(EXCLUDED_ROUTES)]);
    expect(registered.filter((r) => !covered.has(r))).toEqual([]);
  });

  it('names no route the router does not have', () => {
    const known = new Set(registered);
    const named = [...PAGE_TARGETS.map((t) => t.route), ...Object.keys(EXCLUDED_ROUTES)];
    expect(named.filter((r) => !known.has(r))).toEqual([]);
  });

  it('does not exclude a route it also scans', () => {
    const scanned = new Set(PAGE_TARGETS.map((t) => t.route));
    expect(Object.keys(EXCLUDED_ROUTES).filter((r) => scanned.has(r))).toEqual([]);
  });

  it('gives every target a unique name', () => {
    const names = PAGE_TARGETS.map((t) => t.name);
    expect(new Set(names).size).toBe(names.length);
  });

  it('states a reason for every exclusion', () => {
    expect(Object.values(EXCLUDED_ROUTES).every((why) => why.trim().length > 20)).toBe(true);
  });
});
