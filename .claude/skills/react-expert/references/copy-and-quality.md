# UI copy and quality floor

Adapted from Anthropic's `frontend-design` skill (anthropics/skills, Apache-2.0),
cut to what fits an app built on a fixed design system. Its creative half
(inventing palettes, fonts, hero layouts) does **not** apply here: the DS sets
the look. Use creative design only when building a new component inside the DS.

## UI copy (de and en)

Strings live in `web/src/i18n/translations*.ts`; both languages get the same
care.

- Every word earns its place and does one job.
- Write from the end user's side, in plain terms, not system terms.
- Active voice. A button names its action ("Speichern", "Save changes"), never
  "Submit" / "OK". Keep action names consistent across a flow.
- Errors say what went wrong and how to fix it, without apologising. Backend
  error codes map to translation keys (`docs/user-error-messages.md`,
  `web/src/utils/userErrors.ts`); a new code needs both.
- Empty states invite an action ("Noch keine Glossare — Glossar anlegen").
- Plain verbs, sentence case, matched to the audience (university staff and
  students). No jargon, no exclamation marks.
- Placeholder copy is written deliberately; no lorem ipsum, no "Test".

## Quality floor (every view, never announced)

- Works at phone width: 16px gutter, no horizontal page scroll.
- Visible keyboard focus; everything reachable and operable by keyboard; correct
  roles and accessible names (`aria-label` on icon-only controls, labelled form
  fields).
- Respects `prefers-reduced-motion`; motion only responds to a user action and
  shows what changed. No decorative entrance animations.
- Light and dark theme both correct (DS tokens only; no hard-coded colours).
- Contrast and text size meet WCAG AA; the Storybook a11y addon runs in
  `test:stories` and `test:stories:dark-a11y`.

## Restraint

- Concentrate emphasis in one element; keep the rest quiet.
- Borders, dividers, numbering and labels must encode information, not decorate.
- Before finishing a view, do a "remove one accessory" pass: drop one thing that
  is decoration.
- Screenshot the result in the dev preview (light and dark, mobile and desktop)
  and critique it against this list.

## Planning a new view

1. State the subject, audience and primary job in one sentence.
2. Sketch the layout from existing DS layouts as an ASCII wireframe.
3. Check it against the brief and against `docs/ui-views.md` conventions; fix
   anything generic or duplicated before writing code.
4. Build, then run the quality floor above.
