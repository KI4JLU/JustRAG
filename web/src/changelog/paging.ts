/** Releases per page. */
export const CHANGELOG_PAGE_SIZE = 10;

/** The page numbers to link, 1-based: all of them up to seven, else the ends and the pages around the current one, gaps as null. */
export function pageList(current: number, count: number): (number | null)[] {
  if (count <= 7) return Array.from({ length: count }, (_, i) => i + 1);
  const from = Math.max(2, Math.min(current - 1, count - 4));
  const to = Math.min(count - 1, Math.max(current + 1, 5));
  return [1, ...(from > 2 ? [null] : []), ...Array.from({ length: to - from + 1 }, (_, i) => from + i), ...(to < count - 1 ? [null] : []), count];
}
