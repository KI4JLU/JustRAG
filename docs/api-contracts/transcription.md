# Transcription contract (draft, web side)

What the web app's upload queue reads and sends. **A draft from the web side** (Atlas#265): the
routes are the backend's to decide (Atlas#266). It is taken from the JLU Campus contract and cut
down to the first slice, the upload queue. A change on the server's side only touches
`web/src/components/transcription/api.ts` and `types.ts`.

Base `/api/transcription`. Session as for every route, the user's own data only, errors in the API's
error shape (`code`, mapped by `web/src/utils/userErrors.ts`).

## Switch

`GET /config` → `{ enabled, llmCorrection, limits: { maxFileBytes, maxActiveJobs, maxDurationSeconds | null } }`.
`llmCorrection` says whether the AI optimisation is offered (on when left out); without it the option is
shown off and disabled.
The UI reads `enabled` to show or hide the entry; any failure (a 403 included) hides it. A file
over `maxFileBytes` is refused in the browser before it is sent; the server checks again.

## Routes

| Route | Purpose | Answer |
|---|---|---|
| `GET /jobs` | the user's jobs not saved, deleted or expired | `{ jobs: Job[] }` |
| `POST /jobs` | create a job per file: `{ groupId, groupOrder, filename, size, mimeType, language, speakerCount, llmCorrection }` | `201 { job, upload: { url, method: "PUT", headers } }` |
| `PUT <upload.url>` | the file's bytes in one request, `Content-Length` exactly `size` | `204`; `409` unless the job is `uploading`; `400` on a size mismatch |
| `GET /jobs/{id}` | one job; a completed one carries its `result` | `Job` |
| `GET /jobs/{id}/audio/file` | the job's audio, for the player; the UI fetches it as a `Blob` with the session's header | bytes |
| `DELETE /jobs/{id}` | remove | `204`, also when gone |
| `GET /templates` | the summary templates: the built-in ones, then the user's own | `{ templates: Template[] }` |
| `DELETE /templates/{id}` | one of the user's own templates | `204`; `403` for a built-in one, `404` when gone |
| `POST /templates` | make a template of the user's own: `{ name, description, structure }` (name 1 to 255 characters, `structure` 1 to 100 blocks, a text up to 5000 characters, a section's `instruction` not empty) | `201 { template }` (own, `builtIn: false`, with its `id`); `400` when invalid |
| `PUT /templates/{id}` | change one of the user's own: the same body, the whole template | `{ template }`; `403` for a built-in one, `404` when gone, `400` when invalid |
| `POST /jobs/{id}/summary` | a model writes a summary of the job's transcript by a template: `{ templateId }`; takes a while | `{ summary: { markdown, templateId, generatedAt } }` |

`groupId`: a uuid the UI makes for each transcript of its queue (files it puts together), `groupOrder`: the file's place in it from 0; a job answers with its `groupId` (`null` when the server does not group). Today every job is still a result of its own.
`Template = { id, name, description, builtIn, structure: Block[] }`, `Block` one of `{ type: "heading", level: 1|2|3, text }`, `{ type: "text", text }`, `{ type: "divider" }`, `{ type: "section", id?, heading, instruction }`; `{{title}}`, `{{date}}`, `{{participants}}` and `{{duration}}` in a block's text are filled by the server. The UI edits a built-in template as a copy (`POST`), an own one in place (`PUT`); the saved template is the one in use. The editor previews fixed blocks with the transcript's own facts filled in; an AI section shows its instruction, not a sample (no trial route).
`language`: `auto | de | en`. `speakerCount`: `auto | single | multi`. `llmCorrection`: boolean, the UI's
„Sprecher per KI optimieren“ (a chat model corrects the text and the speaker assignment), on by default.

## Job

```
{ id, filename, size, mimeType, duration | null,
  status: uploading | queued | transcribing | completed | failed | cancelled,
  progress: { percent | null } | null,
  error: { code, message } | null,
  createdAt, updatedAt, expiresAt | null }
```

`result` (only in `GET /jobs/{id}`, lists leave it out): `{ segments: Segment[], language | null }`, with
`Segment = { id, start, end, text, speaker | null }` (seconds from the start of the audio; `speaker` is a
name, `null` when no voice could be assigned).

The queue polls `GET /jobs/{id}` every 3 seconds for a job that is `queued` or `transcribing`. A `404`
there means the job is gone.

## Errors the queue shows

`413 file_too_large` (+ `limitBytes`), `415 unsupported_file_type`, `429` (too many active jobs),
`403`, `502`/`503` (engine not set up). A job's own `error.code` is shown the same way; a code the
mapper does not know shows „Die Transkription ist fehlgeschlagen." A job that stopped while its bytes
were on their way (`uploading` after a reload) shows „Der Upload wurde unterbrochen".

## Open (the backend decides)

1. The engine and how segments with timestamps come out (today's STT returns only text).
2. The audio with `Range` for the player. Today the UI loads the whole file as a `Blob` (decoded for the
   waveform up to 100 MB); a signed URL or a token in the query would stream it instead.
3. Peaks for long audio.
4. A transcription-specific size limit (audio uploads are capped at 25 MB, `STT_MAX_FILE_MB`).
5. SSE instead of polling.
6. „Sprecher per KI optimieren“ (`llmCorrection`): will #266 have such a function (a chat model corrects the
   text and the speaker assignment; in Campus a capability next to diarization), and will `/config` say
   whether it is available?
7. Groups: several files in one transcript, as in HAWKI (a group such as „Transcript 1“ with a name and an order of its files, the results joined in that order with later timestamps shifted). The queue makes one job and one transcript per file. Will #266 have groups (`groupId`, `groupOrder` on the job, one result per group), or is one transcript per file the plan?
8. Saved transcripts: in HAWKI a result is a saved transcript that lives in a history with a title, an AI subtitle and the user's corrections, while the jobs here expire (`expiresAt`). Will #266 have saved transcripts (title, subtitle, edited segments, history, `PATCH`), or only jobs with a lifetime? Editing, history and the subtitle depend on it.
9. Summaries and templates: will #266 have AI summaries (a chat model writes a summary of the transcript from a template; the Export tab shows „Zusammenfassung“ first, with „Vorlage … Ändern“, „Zusammenfassung erstellen“ and a download) and templates (built in and the user's own: list, create, delete)? Which routes (Campus: `POST /summaries`, `POST /summaries/preview`, `GET/POST/DELETE /templates`), which model, where are the templates kept?
