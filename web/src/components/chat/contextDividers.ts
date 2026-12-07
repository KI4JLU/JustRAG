import type { ContextCompaction } from '../../hooks/useAgentContext';
import type { Message } from '../../types';

// PostgreSQL timestamps distinguish messages within a millisecond; Date.parse alone cannot.
function compareTimestamp(left: string, right: string) {
  const millis = Date.parse(left) - Date.parse(right);
  if (millis !== 0) return millis;
  const fraction = (value: string) => (value.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0');
  return fraction(left).localeCompare(fraction(right));
}

/** The map key is the number of visible messages preceding the card. */
export function contextDividers(messages: Message[], cards?: ContextCompaction[]) {
  const dividers = new Map<number, ContextCompaction[]>();
  if (!cards?.length) return dividers;
  const seen = new Set<string>();
  for (const card of cards) {
    if (seen.has(card.id)) continue;
    seen.add(card.id);
    let lo = 0;
    let hi = messages.length;
    while (lo < hi) {
      const mid = Math.floor((lo + hi) / 2);
      const at = messages[mid].createdAt;
      if (at && compareTimestamp(at, card.through) <= 0) lo = mid + 1;
      else hi = mid;
    }
    const group = dividers.get(lo);
    if (group) group.push(card);
    else dividers.set(lo, [card]);
  }
  return dividers;
}
