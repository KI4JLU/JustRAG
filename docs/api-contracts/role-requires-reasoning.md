# Roles that require reasoning — frontend contract

A role can require reasoning: every answer in it thinks, whatever the turn's
reasoning toggle says. Meant for roles whose prompt is a procedure the model
has to work through before it writes the requested sections (e.g. a
Verwendungsnachweis check). With thinking off, a Qwen-style model works
through such a procedure in the visible answer: long, and less accurate.

Backend only so far; the web client has no control for it yet.

## Where the setting lives

| Role kind | Field | Read | Write |
|---|---|---|---|
| A KB's own role | `behavior.customRoles[].requiresReasoning` (bool, omitted when false) | `GET /api/kb/{id}/assistant-settings`, `GET /api/kb/{id}/behavior` | `PUT /api/kb/{id}/assistant-settings`, `PUT /api/kb/{id}/behavior` — send the role as read, the field included |
| The legacy role („Eigene Rolle") | same field on the `legacy` entry | same | same |
| A role template („Vorlagen") | `requiresReasoning` (bool) | `GET /api/admin/role-templates`, and `roles[].requiresReasoning` in `GET /api/kb-behavior/catalog` | `POST /api/admin/role-templates`, `PUT /api/admin/role-templates/{roleId}` |

A template `PUT` without the `requiresReasoning` key keeps the stored value
(a client from before the setting). An own role saved without the field has
it off: the client must send the role objects it read, unchanged except for
the edits.

## What it does

The role is resolved as the prompt is: the chat's role (`chats.role_id`),
else the KB's active role.

- **Web chat** (`POST /api/kb/{id}/chat`, streaming and not, reformat
  follow-ups included): `reasoningEnabled: false` in such a role answers as
  `reasoningEnabled: true, reasoningLevel: "medium"`. A level the request asked
  for stays. The stream carries `reasoning` frames as with the toggle on.
- **Public API** (`POST /api/v1/kb/{id}/chat`), **OpenAI-compat**,
  **`/owui`** (each streaming and not) and **MCP `ask_kb`**: the same, in the
  KB's active role.
- **Agent chat** (`POST /api/kb/{id}/agui/chat`): a turn without
  `forwardedProps.reasoning` runs at `"medium"`, in the KB's active role,
  when the KB's model is flagged as reasoning.
- The thinking budget (~4096 tokens, `ai/thinking_budget.go`) applies as with
  the toggle on, to answers that are not streamed too: they collect the same
  model stream (`ai.GenerateAnswer`). The agent chat has no budget.

## Suggested UI

- Role editor (KB settings › Verhalten, and „Vorlagen"): a switch
  „Antwortet immer mit Nachdenken" / "Always reasons before answering".
- Chat composer: in a chat whose role requires reasoning, show the reasoning
  toggle on and disabled, with a hint that the role requires it. The chat's
  role is `chats.roleId` (else the KB's active role); the flag comes from the
  catalog (templates) or the KB's behavior (own roles).
