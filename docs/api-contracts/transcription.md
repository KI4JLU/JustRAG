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
| `POST /jobs` | create a job per file: `{ groupId, groupName, groupOrder, filename, size, mimeType, language, speakerCount, llmCorrection }` | `201 { job, upload: { url, method: "PUT", headers } }` |
| `PUT <upload.url>` | the file's bytes in one request, `Content-Length` exactly `size` | `204`; `409` unless the job is `uploading`; `400` on a size mismatch |
| `GET /jobs/{id}` | one job; a completed one carries its `result` | `Job` |
| `GET /jobs/{id}/audio/file` | the job's audio, for the player; the UI fetches it as a `Blob` with the session's header | bytes |
| `DELETE /jobs/{id}` | remove | `204`, also when gone |
| `GET /transcripts/{groupId}` | one transcript: the group's files and, once every file is `completed`, their joined result (see Transcript) | `Transcript`; `404` when the group has no job |
| `DELETE /transcripts/{groupId}` | remove a transcript with all its files | `204`, also when gone |
| `PATCH /transcripts/{groupId}` | the sidebar's menu of a finished transcript: `{ name?, pinned?, unread? }`, only the fields given change (`name` 1 to 255 characters); it does not change `updatedAt` | `204`; `404` when gone, `400` when invalid |
| `GET /templates` | the summary templates: the built-in ones, then the user's own | `{ templates: Template[] }` |
| `DELETE /templates/{id}` | one of the user's own templates | `204`; `403` for a built-in one, `404` when gone |
| `POST /templates` | make a template of the user's own: `{ name, description, structure }` (name 1 to 255 characters, `structure` 1 to 100 blocks, a text up to 5000 characters, a section's `instruction` not empty) | `201 { template }` (own, `builtIn: false`, with its `id`); `400` when invalid |
| `PUT /templates/{id}` | change one of the user's own: the same body, the whole template | `{ template }`; `403` for a built-in one, `404` when gone, `400` when invalid |
| `POST /transcripts/{groupId}/summary` | a model writes a summary of the whole transcript (all its files) by a template: `{ templateId }`; takes a while | `{ summary: { markdown, templateId, generatedAt } }`; `409` while not every file is completed |

`groupId`: a uuid the UI makes for each transcript of its queue (files it puts together), `groupName`: the transcript's name as the queue shows it when its files are started („Transkript 1“; it keeps it), `groupOrder`: the file's place in it from 0; a job answers with its `groupId`, `groupName` and `groupOrder` (`groupId` `null` when the server does not group: such a job is a transcript of its own, keyed by the job's id and named by its file without the extension). A group is one transcript (question 7, decided).
`Template = { id, name, description, builtIn, structure: Block[] }`, `Block` one of `{ type: "heading", level: 1|2|3, text }`, `{ type: "text", text }`, `{ type: "divider" }`, `{ type: "section", id?, heading, instruction }`; `{{title}}`, `{{date}}`, `{{participants}}` and `{{duration}}` in a block's text are filled by the server. The UI edits a built-in template as a copy (`POST`), an own one in place (`PUT`); the saved template is the one in use. The editor previews fixed blocks with the transcript's own facts filled in; an AI section shows its instruction, not a sample (no trial route).
`language`: `auto | de | en`. `speakerCount`: `auto | single | multi`. `llmCorrection`: boolean, the UI's
„Sprecher per KI optimieren“ (a chat model corrects the text and the speaker assignment), on by default.

## Job

```
{ id, groupId | null, groupName | null, groupOrder, pinned, unread, filename, size, mimeType, duration | null,
  status: uploading | queued | transcribing | completed | failed | cancelled,
  progress: { percent | null } | null,
  error: { code, message } | null,
  createdAt, updatedAt, expiresAt | null }
```

`pinned` and `unread` belong to the transcript and are the same on every file of it (`PATCH /transcripts/{groupId}`). `unread` turns `true` when the transcript is finished and `false` when the user opens it (the web sends `{ unread: false }`) or marks it read; the sidebar shows such a transcript with a dot, pinned ones in „Angepinnt“ on top. A rename sets `groupName` (for a job without a group, the transcript is the job itself).

`result` (only in `GET /jobs/{id}`, lists leave it out): `{ segments: Segment[], language | null,
speakerColors? }`, with `Segment = { id, start, end, text, speaker | null }` (seconds from the start of
the audio; `speaker` is a name, `null` when no voice could be assigned). `speakerColors` (optional,
question 10) maps a segment's `speaker` to the colour picked for it; a speaker it leaves out has its
default colour.

## Transcript

```
{ id: groupId, name, status: processing | completed | failed,
  files: [{ jobId, filename, size, duration, start }],
  result: { segments, language | null, speakerColors? } | null,
  createdAt, updatedAt }
```

As ki-chat's „Transcript 1“: the group's files in `groupOrder`; `start` is a file's place on the transcript's
time line, the lengths of the files before it (a file's `duration`, else where its last segment ends).
`result` only once every file is `completed` (`status: completed`; `failed` when one failed or was cancelled):
the files' segments in their order, each file's `start` added to its times, `id` counted on across the files.
A speaker of the same name in two files is one speaker; `speakerColors` takes the first colour picked for a
name. The UI plays the files one after the other on one time line (each file's audio from
`GET /jobs/{jobId}/audio/file`), so `start` must be the same seconds the segments were shifted by. The sidebar's
history lists a group once all its files are completed, under `name`, from `GET /jobs`.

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
7. Groups — **decided** (10.12.2026, as ki-chat): a group is one transcript („Transcript 1“), its files' results joined in their order with later timestamps shifted, one summary and one export of it (see Transcript). #266 needs `groupId`, `groupName` and `groupOrder` on the job and `GET`/`DELETE /transcripts/{groupId}`, `POST /transcripts/{groupId}/summary`. Open: whether the server joins on read or stores the joined result once the last file finishes.
8. Saved transcripts: in HAWKI a result is a saved transcript that lives in a history with a title, an AI subtitle and the user's corrections, while the jobs here expire (`expiresAt`). Will #266 have saved transcripts (title, subtitle, edited segments, history, `PATCH`), or only jobs with a lifetime? Editing, history and the subtitle depend on it.
9. Summaries and templates: will #266 have AI summaries (a chat model writes a summary of the transcript from a template; the Export tab shows „Zusammenfassung“ first, with „Vorlage … Ändern“, „Zusammenfassung erstellen“ and a download) and templates (built in and the user's own: list, create, delete)? Which routes (Campus: `POST /summaries`, `POST /summaries/preview`, `GET/POST/DELETE /templates`), which model, where are the templates kept?
10. Speaker analysis before the transcription („Sprecher anpassen“, as in HAWKI): a chosen file is analysed for its voices first, the user listens to a few stretches of each and names it, then starts the transcript. The web side has it behind `/config` `speakerAnalysis` (default `false`, so nothing shows against a server without it) and works on the in-memory server only. What it needs from #266: a call that returns the voices of a file as `{ id, samples: [{ start, end }] }` (seconds), a way to run it again, and `speakerNames` (voice id → name, only the named ones) on `POST /jobs`, which the segments' `speaker` then carries. Each voice also has a colour (as in ki-chat, picked on the voice's dot): `speakerColors` (voice id → colour, every voice) on `POST /jobs`, which the server keeps and answers as `result.speakerColors` (the segments' `speaker` → colour). A colour is a key of the design system's speaker palette (`category-1` … `category-9`, `brand` — the JLU blue), never a hex value: the key outlives a change of the hues and is dimmed in the dark theme. The server need not know the palette: it stores the key as it is, and the web shows a key it does not know in the speaker's default colour. Later, to change a colour in a finished transcript, as ki-chat's side panel does (`PATCH /req/transcription/{slug}/segments` with `speaker_color_map`): `PATCH /jobs/{id}/speakers` with `{ speakerColors }`. Unnamed voices stay „Sprecher 1“, „Sprecher 2“ … Will #266 have the step, and does it analyse before the upload of the job or as the first stage of it?
