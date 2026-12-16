# docs-check fixtures

Synthetic account statements for the document-check eval (topic agent computing sums in the
code sandbox). Nothing here is real data.

Regenerate (deterministic, seed `20261214`):

```bash
python3 -m venv /tmp/venv && /tmp/venv/bin/pip install reportlab
/tmp/venv/bin/python eval/fixtures/docs-check/gen.py            # PDFs, rules, cases.jsonl
/tmp/venv/bin/python eval/fixtures/docs-check/gen.py --verify   # recompute expected values, exit 0 = consistent
```

- `statements/stmt_01..10.pdf` — 15 to 120 booking rows, 2 to 4 accounts, no printed totals.
  Odd numbers are a ruled table breaking across pages with a repeated header (`layout: table`),
  even numbers are monospaced text lines without a grid (`layout: text`).
- `rules/rules_booking.md` — booking rules the rule question is answered from.
- `cases.jsonl` — one question per line: `id`, `file`, `question`, `expected`, `layout`.
  `expected` entries carry `amount_cents` (integer cents, sign kept) or, for the count
  question, `count`.

Every statement has bookings dated 1 to 14 days after the asked period end (they must not be
summed) and at least one negative booking (Storno).

These are the only statements allowed in the repository. Real statements are confidential and
must never be committed.
