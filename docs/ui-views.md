# UI views

Every view the web app renders and how each one is reached. Code: `web/src/`.

## Finding the current view

- The path names the routed view. The route table is `routing/routes.ts`; `useAppRoute`
  (`routing/navigation.ts`) turns the matched route into an `AppRoute`.
- The root route mounts `app/AppRoot.tsx`, which renders `pages/Login.tsx` or `app/AuthenticatedApp.tsx`.
  `AuthenticatedApp` reads the route and picks what to render; routes carry no components.
- Ids in generated paths are 22-character short ids (`routing/shortId.ts`); a full UUID typed by
  hand resolves too.
- Dialogs sit in URL parameters: `?admin=`, `?settings=`, `?topic=` (`routing/urlDialog.ts`).
- One page has no URL of its own: the RAG settings live in the history entry's state.

## Routes

| URL | `view` | Renders | Shell |
|---|---|---|---|
| `/` | `my-topics` | `pages/MyTopicsView.tsx` | `AppFrame` |
| `/shared` | `shared-topics` | `pages/SharedTopicsView.tsx` | `AppFrame` |
| `/discover` | `discover` | `pages/DiscoverView.tsx` | `AppFrame` |
| `/translator` | `translator` | `pages/TranslatorView.tsx` | `AppFrame` |
| `/join-glossary/<token>` | `join-glossary` | Nothing: the token goes to the glossary join dialog (see signed out), the URL is replaced with `/` | — |
| `/notifications` | `notifications` | `pages/NotificationsView.tsx` | `AppFrame` |
| `/transcription` | `transcription` | `pages/TranscriptionView.tsx` | `AppFrame` |
| `/transcription/<transcript>` | `transcription-result` | `pages/TranscriptionResultView.tsx` | `AppFrame` |
| `/files` | `files` | `pages/FilesView.tsx` | `AppFrame` |
| `/kb/<id>` | `kb` | `components/chat/ChatView.tsx` on a new chat | `AppFrame` with a topic |
| `/c/<id>` | `chat` | `components/chat/ChatView.tsx` on that chat; the chat names its topic | `AppFrame` with a topic |
| `/terms`, `/privacy`, `/accessibility` | same as path | `pages/LegalPage.tsx` | Public page (signed in or out) |
| `/changelog` | same as path | `pages/ChangelogPage.tsx` | Public page (signed in or out); `?page=N` (ten releases a page); `#vYY-M-N` scrolls to a release, on its page when no `page` is given |
| `/setup-password#token=…` | — (`AppRoot` renders it before the route table, signed in or not) | `pages/SetupPassword.tsx` | Full page |
| Anything else, or an id segment that is no id | `not-found` | See redirects | — |

**Redirects** (signed in; the URL is replaced, so back does not return to it)

| Case | Goes to |
|---|---|
| Unknown path | `/` |
| A topic that cannot be resolved | `/` |
| A chat whose topic lookup finds nothing or fails | `/` |
| A chat URL that names no chat of its topic | `/kb/<id>` |
| The open chat is deleted | `/kb/<id>` |
| The first answer in a new chat | `/c/<id>`, keeping the query string |

Signed out, the URL stays as requested and the login screen shows, and a join link is replaced with `/`.
The legal pages and the changelog are public: `AppRoot` renders them before it picks the login or the signed-in app
(paths in `routing/legal.ts`, `PUBLIC_PATHS`), so they look the same either way, nothing redirects away from them
and the usage-policy notice never covers them. The app logo above the title links to `/`.

## Signed out

| Screen | Component | Notes |
|---|---|---|
| Login | `pages/Login.tsx` | Password form when local auth or LDAP is enabled (also the fallback when provider discovery fails); SSO button when OIDC is configured. Variants: session expired, pending invite. |
| Password login | `pages/Login.tsx` on `/admin` | Forces the password form and hides SSO; the same login endpoint. Replaces the URL with `/` on success. Signed in, `/admin` is an unknown path. |
| Legal pages | `pages/LegalPage.tsx` | `/terms`, `/privacy`, `/accessibility`, linked from the login footer (`AuthLayout` `links`, `components/shell/useAuthPageLinks.ts`). |
| Password setup | `pages/SetupPassword.tsx` | `/setup-password#token=…`, the setup or reset link an admin copies in the users panel. Reads the token from the fragment and clears it from the address bar, checks it (`POST /api/auth/password-setup/check`), shows whose account it is in a card (name with @username, e-mail, „Neues Konto" or „Konto aktualisieren", link expiry), then sets the password once (`POST /api/auth/password-setup`) and offers „Zur Anmeldung" (the password login on `/admin`, which shows the form also while local login is off). A second link opened in the same tab starts the page over. A missing, unknown, used or expired link, or local login switched off, shows the reason and no form; a check that got no answer (network, 429, 5xx) offers „Erneut versuchen“ with the same link. The legal links open in a new tab, so the form keeps its link. Also shown signed in: an admin may open a link in their own browser, and the page then leads back to the app („Zurück zur App“); signed in as the link's own account, that session ends with the password change and the login follows. |
| Join link | — | `/join/<token>` is captured before the router starts, kept in `sessionStorage`, and the URL replaced with `/`. After sign-in (and the AI-use notice) `useJoinInvite` resolves it and `JoinInviteDialog` (`components/shell/`) shows one of three states: invitation (Beitreten / Ablehnen), already a member (Als Favorit speichern / Thema öffnen), link revoked. Only „Beitreten" joins. |
| Glossary join link | — | `/join-glossary/<token>` is handled the same way, with its own parked token (`hooks/useJoinLink.ts`). `useJoinGlossary` calls `GET /api/glossary-invites/{token}` and `JoinGlossaryDialog` (`components/shell/`) shows the same three states: invitation with the role the link grants (Beitreten / Ablehnen), already a member (Zur Übersetzung), link revoked. Only „Beitreten" calls `POST …/redeem`; joined, it opens the translator page. |

## The shell (`AppFrame`)

`components/shell/AppChrome.tsx`. One shell for the three overview pages and the topic view, so
the sidebar stays mounted when the main area changes. Layout comes from the design system's
`AppShellLayout`. Full pages render without it.

**Sidebar**

| Part | Content |
|---|---|
| Logo | The configured app name. Inside a topic it is a button to `/`. |
| Bell | `components/notifications/NotificationBell.tsx`, between the logo and the collapse button (DS `sidebarHeaderActions`); in the collapsed rail directly under the expand button. See „Notifications" below |
| Navigation | Search (opens the palette), „Mein Wissen" (`/`), „Geteiltes Wissen" (`/shared`), „Entdecken" (`/discover`), „Dateien" (`/files`), „Übersetzung" (`/translator`; only while the extension is on for the user: `GET /api/translator/config` answers `enabled`) |
| Chat history | `components/history/HistoryPanel.tsx`: filters, empty and filtered-empty states, hover previews, rename (not for a chat marked `chatReadOnly`, which can still be deleted). The expanded list and collapsed icon rail both load another 20 plain chats near the bottom. Folding the history section pauses paging in the expanded list. A row shows one state in place of its chat icon: a dashed circle in the accent colour for a running answer, a question mark while an agent waits for the user (until answered, even once read), a red alert mark for a failed unread answer, a green check for a finished unread one; a read chat with nothing waiting shows its icon. The row menu marks the chat read or unread across devices. Its hover preview shows the same stopped or reason-specific failure notice as the answer. |
| Footer | The user menu (`components/shell/AppUserMenu.tsx`); it also hosts the `?settings=` and `?admin=` dialogs |

**User menu**

| Item | Opens |
|---|---|
| Profil | User settings, tab `profile` |
| Benachrichtigungen | `/notifications`; shows the unread count (without announcements) |
| Admin-Einstellungen | Admin console; roles `admin` and `superadmin` only |
| Einstellungen | User settings |
| Hilfe | Imprint (external link), terms, privacy, accessibility |
| Abmelden | Signs out |

**Search palette** (the nav's search row; ⌘K on Apple platforms, Ctrl+K elsewhere)

| Where | Search | Empty field offers |
|---|---|---|
| Overview page | `GlobalSearch`: topics, sources, chats, chat content; „show all in Entdecken" on topic hits | The other overview pages, account actions |
| Topic | `components/search/TopicSearch.tsx`: the topic's sources, chats and chat content; „search all topics" widens it | New chat, up to three recent chats of the topic, account actions |

The palette has loading, empty, error, rate-limited and unavailable states.

**Narrow screens**

| View | Tabs |
|---|---|
| Overview page | `nav` (sidebar), `page` (content) |
| Topic | `history` (sidebar), `chat`, `files` (sources; only with `seeSources`) |

Inside a topic a swipe moves between the tabs (`hooks/useViewState.ts`).

**Notifications** (`notifications/`, `components/notifications/`; API `docs/api-contracts/notifications.md`)

| Part | Content |
|---|---|
| Bell | DS `CountBadge` in error red: nothing at 0, the unread count from 1, „99+" from 100. Announcements and release entries never count: alone they show a dot. Name „Benachrichtigungen, n ungelesen". Active (popover open or on `/notifications`): the nav row's active tint |
| Popover | A dialog (DS `Popover`): title, „Alle als gelesen markieren", settings (user settings, tab `notifications`), the five newest **unread** entries — read ones only on the page (a row runs its action — open the topic, the file or the chat — and marks it read; without an action, or when the action is a link (an announcement's link), it opens the page), footer „Alle Benachrichtigungen anzeigen". Skeleton while loading; empty and error states |
| Page | `pages/NotificationsView.tsx` on `/notifications`, laid out like „Entdecken": title, description, „Alle als gelesen markieren", settings; „Alle \| Ungelesen", type chips with counts (Alle Typen, Themen, Freigaben, Verarbeitung, Ankündigungen); entries grouped by day (Heute, Gestern, a date), each with its type's icon tile, title, body, topic chip, optional action (Thema öffnen, Datei ersetzen, Chat öffnen, an announcement's link), time, unread dot, mark read/unread and „more" (Entfernen); „Ältere laden" pages by cursor; empty state „Du bist auf dem neuesten Stand"; the 90-day retention note |
| Live | One stream per tab (`NotificationsProvider` over the authenticated app): `fetch` + `eventsource-parser` on `GET /api/notifications/stream`, reconnecting with backoff and a fresh token; lists refetch after every (re)connect and when the tab becomes visible. New entries are announced in a polite live region |
| Outside the app | „(n) " before the window title, a dot on the favicon, `navigator.setAppBadge(n)` (no number for announcements alone); all cleared at 0 and on sign-out |

The copy of every entry is rendered client-side from its `type` and `data`
(`notifications/notificationCopy.ts`, strings in `i18n/translations.notifications.ts`).

**Transcription** (`components/transcription/`, `pages/TranscriptionView.tsx` on `/transcription`; draft contract `docs/api-contracts/transcription.md`)

| Part | Behaviour |
|---|---|
| Entry | A nav row „Transkription" (and a ⌘K entry) only while `GET /api/transcription/config` answers `enabled`; any failure, 403 included, hides it. The page itself says so on a direct visit while it is off |
| Upload queue | DS `FileDropzone` and a file chooser take several files; files dropped anywhere on the page go to the queue too (the drop area takes its own). Each is checked after the choice (extension or MIME type, size up to the config's `maxFileBytes`): refused ones are named in a dismissible alert, a file already in the queue (name, size, modification time) adds nothing |
| Settings | Language (automatic, Deutsch, Englisch), speakers (automatic, one, several) and „Sprecher per KI optimieren“ (`llmCorrection`, on by default; off and disabled when `config.llmCorrection` is false) of the files started next |
| Rows | The files are in transcripts („Transkript 1“, …, the name is the place, so a deletion renumbers): a transcript has a „+“ that opens the file chooser for it and a trash that takes it out with its files (a job on the server is deleted there, after a question); „Neues Transkript hinzufügen“ adds an empty one, and the drop area and a drop on the page go to the last one. Each file is still its own job and its own result; the transcript is sent as `groupId` and `groupOrder`, joining the results of a transcript is open (see the contract). The list's header counts the files and adds up their size („Dateiliste (n)“, „Dateigröße: … gesamt“). DS `Item` per file: name, size and length (read from the file), the DS `WaveformPlayer` (compact) to listen to it before and while it runs (waveform decoded up to 50 MB per file; larger ones show placeholder bars), phase badge (Bereit, Wartet, Wird vorbereitet, Wird hochgeladen, In der Warteschlange, Wird transkribiert, Fertig, Fehlgeschlagen), a DS `Progress` while on its way (upload 2 to 40 %, the server's share to 100 %), the reason when it failed, „Erneut versuchen" (only where the browser still has the bytes) and remove (a file with a job on the server asks first and is deleted there) |
| Verlauf | On the transcription pages the sidebar's „Verlauf“ lists the finished transcripts instead of the chats (`TranscriptionHistoryPanel.tsx`, as ki-chat lists them beside its transcript page; a group of files once all of them are done, `transcripts.ts` `finishedTranscripts`): „Neue Transkription“, the ranges „Heute“, „Letzte 7 Tage“, „Letzte 30 Tage“ and „Älter“ (by the day its last file finished, `groupByAge`), a row per transcript exactly as a chat row of „Mein Wissen“ (the chat icon, its name — „Transkript 1“, a file without a group by its name without the extension —, at the end the „Transkription“ icon where a chat has its overview's). A click opens `/transcription/<transcript>`, the open one is marked in the primary tint, the ⋯ menu deletes it after a question (and leaves the page when it is the open one). The list is one module store (`transcriptionHistory.ts`); the queue page tells it to read `listJobs` again when a file finishes or a finished one is deleted. The chats' history is not touched and is back on every other page |
| Speakers | With `config.speakerAnalysis` a file that is analysed but not started offers „Sprecher anpassen“ (`SpeakerDialog.tsx`, as in ki-chat): the voices the analysis found, each with its colour (the DS `SpeakerColorPicker`: the dot grows and darkens on hover and opens ten colours, 5×2, as ki-chat's avatar picker; a voice starts with the colour of its place in the order of `blocks.ts`, one put in takes the first colour no other voice has, one found again by a new analysis keeps its own), a name field (a voice left with its default name counts as without a name), a button to take it out, stretches of it to listen to (start and end can be changed, one can be added or deleted) and a block to add a voice the analysis missed; „Analyse wiederholen“ runs the analysis again: meanwhile the form stays as it is, at its height, an open sample editor too, all of it disabled (a disabled, `inert`, `aria-busy` fieldset; „Speichern“ waits), the button says „Analysiere Sprecher …“ with a spinner and a status says „Die Sprecher werden analysiert …“; once the new voices come they replace the form in one change (the names go, the editors close, a voice found again keeps its colour). A run that fails leaves the voices found before, with a warning. Two voice cards in skeleton (`VoiceFormSkeleton`) stand only where the first analysis of a file is not done yet. The named voices go with the job as `speakerNames` (voice id → name), every voice's colour as `speakerColors` (voice id → palette key); colour and name are kept with „Speichern“. Off by default, so nothing shows against a server without the step; today it works on the in-memory server only (contract, question 10) |
| Work | `components/transcription/queueStore.ts` runs each file: create the job, `PUT` the bytes, poll the job every 3 s. At most `maxActiveJobs` files are on their way, the rest wait. Jobs the server still has for the user come back after a reload, without their files |
| Result | A transcript whose files are all completed has one button in its row, „Transkript 1 öffnen“ (as ki-chat's): `/transcription/<transcript>` (`pages/TranscriptionResultView.tsx`, `components/transcription/ResultView.tsx`, `GET /transcripts/{groupId}`), read only: the text of all its files after each other, the later files' times from the start of the first, one title (the transcript's name). The DS `WaveformPlaylist` over the files' audio (each fetched through axios as a `Blob`, so the session's header goes with it): one waveform and one time line over all of them, a thin line where a file ends, played through, its bars coloured by speaker; the text as speaker blocks (`blocks.ts`: consecutive segments of one speaker, speech without a speaker cut after a pause over 3 s or 45 s), each in the colour picked for its speaker (`result.speakerColors`), else in its default: the DS speaker colours in an order that starts calm — blue, teal, purple, orange, green — keeps the pink for the sixth speaker and the brand blue for the tenth, then again with name, `[hh:mm:ss]` (jumps the player there), play from its dot, copy. Two tabs (DS `SegmentedControl`): „Vorschau“ (below) and „Export“; „Korrekturen“ follows with editing. The preview stays mounted while the export shows, so the audio is not cut off. **Export** (`ExportPanel.tsx`): the documents on the left, starting with „Zusammenfassung“ — written by a model from a template (`SummaryPane.tsx`: the template and „Ändern“, which opens `TemplatePicker.tsx` in the place of the preview with the built-in templates and the user's own — „Verwenden“, „Anpassen“ (a built-in one opens as a copy), „Neue Vorlage“, an own one can be deleted after a question — and `TemplateEditor.tsx`, which takes the whole tab: name, palette (the transcript's facts, fixed text, AI sections), the blocks in order (arrows, delete), a live preview with the facts filled in, saving makes the template the one in use (`templateDraft.ts` holds the logic); nothing written yet shows what the template will write („Das wird erstellt“, its section headings over grey lines) and „Zusammenfassung erstellen“; the finished summary is shown as Markdown with „Neu erstellen“; it stays while the tab changes; the chosen template is remembered in the browser) — and the others, made in the browser: „Volltext-Transkript“ (Word, PDF, Markdown or text; Word and PDF are made on demand by `docx` and `jspdf`, loaded when first used), „Untertitel“ (SRT or WebVTT, one cue per segment, a named speaker leads it), „Rohdaten (JSON)“ — and „Zusammenfassung“ shown as not available (it needs the server); on the right the preview and, under it, „Herunterladen als“ with a split button (the chevron chooses the format, the button says „Als DOCX herunterladen“) and „Kopieren“. The result has the frame's bar, as a topic: „Transkription / Transkript 1“ (`TranscriptionBreadcrumb.tsx`; the first step leads back to the queue, the name comes from the finished transcripts the sidebar lists); the page keeps its headings for the outline only. The text is downloaded from the „Export“ tab. The player card stays at the top while the text scrolls. The block the player is in is marked (`aria-current`, tinted) and scrolled into view while it plays. The text shows at once; an audio that cannot be loaded leaves it and says so. Not finished, gone or failed to load: said, with „Erneut laden“ for an error |
| Not yet | A colour choice for a voice (a voice's colour follows its place), correction (the „Korrekturen“ tab), drag and drop in the template editor, a trial of an AI section |

`VITE_TRANSCRIPTION_FAKE=1` on a dev server swaps the routes for an in-memory server
(`components/transcription/fakeApi.ts`) while the backend routes do not exist (Atlas#266).

## Overview pages

| View | Shows | Cards | Filter chips |
|---|---|---|---|
| `MyTopicsView` | Topics the user owns | `PrivateKbCard` (`KbCard.tsx`); card or list layout | „Alle", „Favoriten", „Privat", „Geteilt", categories, „+" |
| `SharedTopicsView` | Private shares plus public topics the user joined | `PrivateKbCard`; card or list layout | „Alle", „Favoriten", „Öffentlich", „Geteilt", categories, „+" |
| `DiscoverView` | The catalog (`KbCatalogPanel`): published public topics, plus staged ones the user is a member of | Catalog cards and rows | „Alle", „Favoriten", „Beigetreten", categories, „+" |
| `FilesView` | The user's file library (`/api/library`) with folders and the topics each file is a source in | DS `TreeGrid` list (folders → files → linked topics from the Themen chip) or „Raster" of `FileTile`s with previews, one folder level at a time | „Alle", „Dokumente", „Web", „Präsentationen", „Tabellen", „Bilder", „Ohne Thema · n" |

Categories are the platform's; each user chooses which chips show.

- States on „Mein Wissen" and „Geteiltes Wissen": no topics, no filter matches, load failed
  (with retry) — `TopicsEmptyState`. The catalog uses skeletons while loading.
- „Entdecken": a card or title opens a joined topic; any other opens the join dialog first, whose
  „Beitreten" creates a membership with role `view` — for system admins and superadmins too, who
  join like everyone else (they keep managing the topic through the admin settings without
  joining); joined cards show „Beigetreten". The catalog shows 8 cards,
  „n weitere anzeigen" adds 24 at a time (memoised cards), and the next server page (48, `limit`/
  `offset`) is fetched when the loaded ones run out, at the number of rows the server has sent
  (a repeated row is shown once); an empty page ends the paging, and after the server's last page
  the count left comes from the loaded cards, not its total. A failed page shows the error toast and
  keeps the paging state, so the next click asks for it again; „Beigetreten" asks the server for
  `joined=true`.
- „Geteiltes Wissen": the star marks a favorite and „Verlassen …" is in the topic menu of a topic
  the user is a member of (`myRole`; a system admin seeing a staged topic without membership gets
  none). The confirmation names the topic, explains how to return, and, when
  `GET /api/kb/{id}/membership/impact` reports chats, shows an unchecked chat-deletion checkbox if
  it reports `canKeepChats` (a published public topic), otherwise a line that the chats are
  deleted (without chats, a line says nothing is deleted). The footer has „Abbrechen" and
  destructive „Verlassen". Where allowed, leaving keeps chats by default (`POST /api/kb/{id}/leave`;
  deleting them uses `DELETE …/membership`). You can reopen kept chats in history and rejoin
  through „Entdecken"; until then the composer, edit, regenerate, „Von hier abzweigen", answer
  feedback and the Word export give way to „Beitreten".
- A public topic the user joined themselves that is set back to not published (staged,
  `chatReadOnly`): its chats stay readable, but the composer gives way to a notice („Dieses Thema
  ist gerade nicht veröffentlicht. …", `TopicReadOnlyBar`) and edit, regenerate, „Von hier
  abzweigen", answer feedback, starter questions and the rating card are hidden; a send refused
  with `kb_not_published_readonly` switches the open chat to this state. Explicit members and
  topic admins are unaffected. For private and staged topics, the kept chats leave the
  history at once (the server's history list hides them) until you regain access through a new
  invitation. The topic's usage counts are retained in either case (not shown in the dialog).
- „+" in the chip row opens `CategoryManagerModal`.
- Card actions, for users with topic-settings rights: „Einstellungen" opens the topic's settings
  on `start`, „Teilen" on `members`.
- Creating and renaming a topic use a text-entry dialog.
- „Dateien": upload and „Neuer Ordner" in the header; a selection (checkbox) brings the
  `SelectionActionBar` with „Zu Thema hinzufügen" (topics with `addSources`), „Verschieben" and
  „Löschen". Deleting a file confirms with the topics that lose it; „Entfernen" on a topic row
  deletes only that topic's copy (`manageSources` there). Deleting a folder moves its contents up.
  „Vorschau" (the eye on a row, a click on a Raster tile, the eye in the side panel's „Dateien")
  opens the sources list's preview dialogs on the library routes; a spreadsheet shows the tables of a
  topic copy that finished embedding, else a hint. Dropping a file that already is a source on the
  sources list marks its row for a moment instead of adding it again.
  A web research report (`origin: research`) shows as its goal; its „…" menu adds „Als
  Word-Dokument exportieren" and, while web search is on and its topic exists, „Erneut
  recherchieren" (a new run in that topic whose report replaces this one there).
- Access rules: `docs/kb-access.md`.

## Topic view

Rendered for `/kb/<id>` and `/c/<id>`. While the topic resolves, the main area shows a spinner for a new chat or a transcript skeleton for a saved chat.

| Area | Component | Shown |
|---|---|---|
| Top bar | Breadcrumb „section / topic" and the topic-settings gear | Gear: users with topic-settings rights |
| Main | `components/chat/ChatView.tsx` | Always |
| Right column | `components/sources/SourcesPanel.tsx` | With `seeSources`; without it the desktop shows a locked sources control |

**Topic-settings rights** (`utils/kbAccess.ts`): the topic's owner and KB admins, superadmins, and
system admins on a public topic — also after they joined it (their `view` row does not lower them). They gate the gear, the
card actions, the first-source pencil and `?topic=`.

### Chat states

Opening a chat with a running answer restores its saved text and resumes the stream.
The composer can stop the turn. Stopped answers keep their partial text and have no
button. Failed answers keep their partial text, show the reason and offer
**Retry**; neither shows the "no matching sources" line. The history clears the unread marker when that revision is shown in
the open transcript. The **Open running answer** action in a busy-chat toast
opens that chat and selects the running answer.

All inside `ChatView`.

| State | When |
|---|---|
| Opening a saved chat | The transcript skeleton occupies the conversation column until the requested messages arrive. |
| Saved messages unavailable | The chat URL stays open with a retry action. An empty saved chat shows the transcript and composer. |
| Start loading | A chat with no messages, no chosen role and no id, while the start page or the file availability is not known yet: skeleton and inert composer |
| Start page | A new chat: the topic's configured start — role entries, starter questions, an instruction card, input or upload-only; plain input when nothing is configured. Choosing a role can open an input, task or file step, or send its instruction at once; a file step sends after the upload. |
| Public topic without membership | The start page is readable. A lock, explanation, star and „Beitreten" replace the composer and its start actions. Joining enables the composer and adds the topic to „Geteiltes Wissen" immediately. System admins and superadmins see the same bar on a published topic until they join (`kbRequiresJoin`: no membership row); a staged topic needs no join. |
| No sources | A non-public topic whose file list is loaded, visible to the user and holds no completed file: sending is blocked. With `addSources` and an empty chat, the first-source prompt shows; its pencil opens the topic settings. |
| Conversation | A chat with messages. While a turn runs and neither text nor reasoning has arrived, a status line shows. |
| Editing a message | The user message's bubble becomes an inline editor |

The composer blocks sending while an attachment is uploading or has failed. Its web-search
action needs the site flag `chat_web_search_enabled`. A send refused with `403 kb_join_required`
shows „Tritt dem Thema bei und sende deine Frage erneut." (EN „Join the topic, then send your question again.") via
`errorKbJoinRequired` in the shared user-error mapper.

Two prompts of the publication process sit in the chat (`components/publication`):

- **Expert review** (`ReviewRequestBanner`, in the stage's header row on start page and transcript):
  for a person the system admins asked for an expert review of the topic (`GET
  /api/kb/{id}/publication/review`). „Empfehlung abgeben" opens the recommendation dialog; after it the
  read access ends and the app goes to „Geteiltes Wissen".
- **Topic rating** (`TopicRatingCard`, under the last answer): asks a member whose rating counts
  (not someone who runs the topic — owner, KB admin, superadmin, system admin on a public topic —
  no preview) after their third chat in the topic, until they have a current rating. A rating too
  old to count is asked for again („Ist … noch so hilfreich …?"), prefilled with the old stars and
  comment. „Später" hides it for seven days, ✕ for good (per browser).
- **Rating dialog** (`TopicRatingDialog`, over any view): the `rating_requested` notification's
  „Jetzt bewerten" opens it, so the reminder works before the card would show. It rates for anyone
  with an own chat in the topic (the server refuses others, `rating_requires_use`), prefills an
  existing rating, and otherwise says why there is nothing to rate (never used, not joined on a
  published public topic, or runs the topic).

The negative answer feedback popover offers reason chips, „Kopie dieses Chats mitsenden“ (on by default) and „Namen mitsenden“ (off by default). „Technisches Problem“ adds a kind selector, includes a read-only copy and sends the report to system admins. Sending confirms with a toast („Danke, Rückmeldung gesendet“, „Kommentar gespeichert“ for a thumbs-up's comment, „Meldung an die Administration gesendet“ for a report).

### Overlays in the chat

| Overlay | Opened from |
|---|---|
| Citation popover (pointer) or bottom sheet (touch) | A citation chip (`sources/CitationChip.tsx`); needs `seeCitations` |
| Citations and source side panel | The citations launcher opens the `citations` list; a chip's source action, an answer's source list or a list entry opens the `citation` tab. A source a replace removed since the answer (`GET /api/files/{id}/version`) shows a notice in the tab: it still opens as the cited version while the older library file exists (with „Neue Fassung öffnen“), else the full view and download open the copy that took its place, without marks; with no copy left there is neither |
| Table preview (`LocalTablePreviewDialog`) | „Maximize" on a Markdown table |
| Feedback comment popover | Rating an answer |
| Upload storage notice (`UploadStorageNoticeDialog`) | The first source upload and the first chat upload, each until accepted (stored per user and browser) |

### Dialogs opened from the topic view

| Dialog | Component | Opened from |
|---|---|---|
| Topic settings | `components/topics/KbSettingsDialog.tsx` | The gear, the first-source prompt, a topic card; `?topic=` |
| Add source | `TextSourceModal`, `WebsiteModal` (links become chips as they are entered, invalid ones red; each is its own source; failed links stay as red chips with their reason), `RssModal`, `ConfluenceModal` (connection, space, scope, options, confirmation), `GitRepoModal` | The sources column, with `addSources`. Confluence, git and web search need their site flags. Upload opens the system file picker or takes a drop. |
| Existing text | `TextSourceModal` | Adding text already listed in Files shows its name, date and linked topics. Use the existing file or add a new file, or cancel to return to the draft. If the file disappears, the form keeps the draft and explains how to add it again. If another tab already added the source, the dialog closes and Sources reloads. |
| Source details | `SourceDetailsModal` | An RSS, Confluence or git source row, or a crawl of several pages. A website of one page opens as that page in the text viewer, with its last sync and „Jetzt neu abrufen“ |
| Hover preview | `sidebar/SourceHoverPreview` | A file or synced-source row |
| Text viewer | `TextSourceViewer` (`sidebar/TextSourceModal.tsx`) | See file previews; also shows a document's extracted text |
| PDF preview | `PdfPreviewModal` | See file previews |
| Media preview | `MediaPreviewModal` | See file previews |
| Table preview | `tablePreview/TablePreviewDialog` (sheet tabs, row details) | A spreadsheet source |
| Web results | `WebResultsEditor` (full screen) | Opens when a fast source search finishes; reopened from the sources search box. Added websites skip it. On a phone, choosing a result switches from the list to the editor. Deep research shows its progress in the sources column instead: the run is the server's, so the line comes back after a reload and only „Abbrechen" stops it; its report lands in the library and the topic's sources. |

**File previews** open from: a file row, an entry in a synced source's details, a search hit
(global or topic), a cited source's full view, a citation in the comparison view, a finished
composer upload, and an attachment chip on a sent message. Opening a KB file needs
`previewSources`; without it a global search hit opens the topic only, and the topic's own
search leaves such hits out. The previews' download action needs `downloadSources` of the
file's own topic (a library attachment is always downloadable). Attachments preview as PDF,
text, Markdown, image, audio or video; Word files and spreadsheets do not.

## Extension: translation

`pages/TranslatorView.tsx`, components in `components/translator/`. Reached from the „Übersetzung" nav row; while `translator_enabled` is
off the row is hidden and a direct visit says so. Texts only pass through the server; the tab's `sessionStorage` keeps the page's text, settings and what the last request was made with, for the signed-in user only (`translatorSessionStorage.ts`: another user's session is deleted unread; logout and a 401 clear it; a closed page writes nothing more).

| Part | Component | Content |
|---|---|---|
| Mode | `SegmentedControl` in the page | „Text übersetzen" (translate) and „Text überarbeiten" (rephrase); each mode keeps its own text and result |
| Languages | `LanguageMenu`, `translatorStore`, `languages.ts`, `languageSample.ts` | Source and target are never the same language (English variants count as one). While the source is „Automatisch" (or detected) the target follows it: the preferred target, or — for a text already in that language — the UI language, or German ↔ English for a text in the UI language (German text → English, English text → German). A target chosen by hand stays until it becomes the source's language; a new or cleared text hands the target back. A language chosen by hand (source, target, or a newly starred target) translates a shown result again at once, with live editing off too; before the first result, live editing decides. The preferred target is starred in the target menu (a star per row; Shift+Enter on a row; starring the starred one again goes back to the default) and remembered in the browser (`justrag.translator.preferredTarget`, `usePreferredTarget`); the default is the language opposite the UI language. Detection samples the prose of code and markup (text between tags, readable attributes, comments, string literals; the running text of LaTeX; escaped markup from the formatted field is read as typed), the longest pieces first, so an English heading over German text does not decide it; code or markup without prose is not detected |
| Text board | `TextBoard`, `OutputBoard`, `LanguageMenu` | Source and editable result side by side (DS `SplitBoard`), languages on top (swap, detected source), counts, copy, the main button (Ctrl/Cmd+Enter); a click on a result sentence opens `SentenceMenu`, a DS `FloatingToolbar` (undo, other wordings, other words, into the source); from the keyboard, Alt+Enter or Shift+F10 (or the context-menu key) opens it on the sentence the caret is in with focus inside (← → between actions, ↓ into the suggestions, Escape back to the text) |
| Settings card | `TranslatorSettings` | Live editing and „Formatierung" (both on by default), „Änderungen anzeigen" (rephrase; the changes are marked in the formatted result too, `old → new`, and on the plain text when formatting is off), „Formatierung" (on: every format is shown formatted, off: the raw text as it is. `textFormat.ts` tells the source's format by its shape — prose, Markdown, HTML/XML, LaTeX or code with its programming language, shown as a badge beside the count — and the request names it. Prose and Markdown are written in the DS `MarkdownField`, a Tiptap field without toolbar, and the result is shown in `Markdown` inside `SplitBoardContent`. HTML (sanitised, without the page's classes, styles, scripts and forms), LaTeX (sections, emphasis, lists, quotes, tables, figures, footnotes; math by KaTeX, loaded on first use; unknown commands muted) and code (coloured; comments and strings with prose in them emphasised) are rendered by `FormattedDocument`: in the source each piece of readable text is editable in place and written back escaped into its exact place in the code, while the markup and code around it cannot be changed there (`formatView.ts`); the result is shown the same way, read-only. Markup or code pasted into the markdown field goes in as it is, never parsed as markdown. What is sent and copied is always the raw text; the sentence menu opens on the plain board and on the result rendered by `FormattedDocument`, whose sentences mark their source sentence; kept in the tab's session, a stored session without the switch starts on), „Synchrones Scrollen" (off by default: the user's scrolling of one side scrolls the other, keeping the sentence on the line last lined up (else the middle) level with its counterpart, by share of length where a side marks no sentences, `useScrollLock`; while on, a click on a result sentence only marks its source sentence and scrolls it into view when it is not; kept in the session). From 768px a button („Einstellungen") at the end of the row of the modes shows the settings: from 1280px wide as a column beside the board (open to start with, level with the board; the button hides it), below that as a card under the button, the sources card's pattern (DS `InlineCitationCard` with `asChild`: it opens when the pointer rests on the button, a click or Enter pins it and takes the focus in, Escape closes), lying over the page; below 768px they are the frame's right-area bottom sheet („Einstellungen", toggle top right). Both hold glossaries (choose, „Glossare verwalten"), style, tone and formality (one of them at most) |
| Glossary dialog | `GlossaryDialog` | List with each glossary's owner, size and the caller's role; every view below the list (new, edit or details, import, sharing) has the DS `BreadcrumbBack` („‹ Glossare") above its title in the header, back to the list, and ✕ closes the dialog; the header and the footer stay in view while a long view (a glossary of hundreds of pairs) scrolls between them (DS `DialogContent scrollable="body"` and `DialogBody`); a row offers what the flags `canEdit`, `canManage`, `canDelete` allow: view or edit (`GlossaryForm`: from 8 pairs on a search field shows only the pairs with the text in either term, in any case, with their numbers kept and a count; Enter in it does not save; adding a pair ends the search), „Freigabe" (`GlossarySharing`: visibility `private`/`global` and the shared `people/SharingPanel` — members, bulk add by username, pending invites, invite links opening `/join-glossary/<token>`, ownership transfer), delete (owner), leave (everyone else); new glossary and CSV import (`GlossaryImportForm`, 5 MiB), both off until the list (with the languages a term can be in) is read; a failed read shows „Erneut versuchen"; the sharing view re-reads the glossary from the list after a transfer or a visibility change |

Errors: `translator_model_failed` (502) and `translator_disabled` (403) have their own messages, a 429 the shared one
(`docs/user-error-messages.md`). Roles and rights: `docs/glossary-access.md`.

## URL dialogs

- Opening adds a history entry, switching sections replaces it, closing goes back.
- A dialog opened by a link is closed by removing the parameter (replace).
- A bare parameter or an unknown value opens the first section.
- `?settings=` and `?admin=` work where the user menu is mounted: the pages that use the shell.
  Full pages ignore them.

### `?settings=` — user settings

`components/settings/UserSettingsModal.tsx`

| Tab | Content |
|---|---|
| `general` | Theme, contrast, accent colour, colours, language |
| `chat` | Prompt suggestions, follow-up questions, auto-scroll, chat width |
| `profile` | Username, first name, last name, e-mail, role; read-only. For LDAP and SSO accounts name and e-mail come from the login provider (refreshed at every login, loaded again on app start) with a note saying so; for a local account the admins change name and role. E-mail (`AccountEmailRow`, `GET /api/user/email`): a local account changes it with „Ändern“ → new address → „Link senden“; it stays until the link mailed to the new address is opened (`/notifications?settings=profile#verifyEmail=<token>` confirms, toasts and clears the fragment); while a link is out the row says so. A local account gets „Passwort ändern": a sub-screen with current, new and repeated password, actions in the footer; a success signs the user out everywhere, here too. A system account (`admin`, `ilias-lfassistant`) gets a note instead: the installation sets its password |
| `connectors` | API keys (roles `api-user`, `admin`, `superadmin`), Confluence token (site flag `confluence_enabled`); an unavailable connector shows disabled |
| `notifications` | Per notification type: In-App, E-Mail or Aus, saved on change. E-Mail is hidden when the server reports `emailAvailable: false`. When it is available, a row says where mail goes (the profile address, or that there is none) with „Zum Profil“; no address input here |

### `?topic=` — topic settings

`components/topics/KbSettingsDialog.tsx`. Works on `/kb/<id>` and `/c/<id>` once the topic is resolved
and the user has topic-settings rights. Navigating to another topic drops the parameter.

| Section | Component | Sub-screens |
|---|---|---|
| `start` | `kbSettings/assistant/StartPageSection` | Title and chat-start editors, role-chat preview |
| `behavior` | `kbSettings/assistant/BehaviorSection` | Role editor, role preview, template details with copy |
| `roles` | `kbSettings/KbRolesRightsTab` (source permissions per role) | — |
| `members` | `kbSettings/KbMembersPanel` | „Add members" with tabs `usernames` and `links` |
| `feedback` | `kbSettings/feedback/FeedbackSection` | Rating and answer-feedback summary, „Häufige Ursachen", item list (`Offen`/`Erledigt`/`Positiv`/`Alle`, paged by the server's cursor, „Mehr laden" one page at a time) → item detail (`FeedbackDetail`, breadcrumb „Feedback · Rückmeldung vom …") → „Rückmeldung erledigen" dialog. Owns the footer. The detail shows the name only with consent and opens a read-only chat copy with frozen citation passages when available |
| `publication` | `kbSettings/publication/PublicationSection` | Readiness checkup (content + group test), category input, note, „Zur Veröffentlichung vorschlagen"; an open proposal shows its progress and „Vorschlag zurückziehen"; a public topic its state. Owners and KB admins edit the freshness interval here. Owns the footer |
| `versions` | `kbSettings/assistant/VersionHistorySection` | Expandable version details |

`start`, `behavior` and `versions` wait for the assistant settings to load and offer a retry on
failure.

### `?admin=` — admin console

`components/admin/AdminUI.tsx`. Roles `admin` and `superadmin`; for anyone else the shell removes the parameter.
A section the user may not see falls back to `configs`.

| Section | Component | Visible to | Sub-screens |
|---|---|---|---|
| `configs` | `admin/AdminConfigsTab` (AI models) | Admin | Create and edit form |
| `auth` | `admin/AdminAuthTab` | Superadmin | Create and edit form; the local-login switch (`admin/LocalLoginSetting`, `local_auth_enabled`) above the providers, locked off while `DISABLE_LOCAL_AUTH` is set |
| `search` | `admin/AdminSearchTab` | Superadmin | — |
| `agent` | `admin/AdminAgentTab` | Superadmin | — |
| `site` | `admin/AdminSiteTab` | Superadmin | — |
| `extensions` | `admin/AdminExtensionsTab` | Superadmin | One block per extension; „Übersetzung": on/off (`translator_enabled`) and the Fast Tier model in use (read-only) |
| `notice` | `admin/AdminSystemNoticeTab` | Admin | — |
| `kb-overview` | `components/admin/KBOverviewDashboard.tsx` (rows `admin/KbOverviewRows`) | Admin | Search (name, owner), filter chips with counts (Alle / Geteilt / Global / Probleme), sort menu, „Kennzahlen" popover for the optional columns (desktop); a notice counts the topics with failed or flagged sources and filters to them; one page at a time (20/50/100) with a pager. DS `Table` on desktop (row ⋯ on hover/focus; „Größe" left out while the pane is under 44rem), cards on a phone. No page heading of its own: the console titles the section. Row menu: „Bearbeiten" opens „Thema-Einstellungen" over the console (`admin/AdminKbSettingsDialog`) for global, shared and the admin's own topics, without membership; „RAG-Settings" (deprecated); publish (non-public topics); transfer ownership and delete by typed name (both superadmin). Queue figures live in System Health |
| `global-kbs` | `admin/AdminGlobalKbsTab` | Admin | Take-back dialog with an owner picker and the count of self-joined members who lose access; „Bearbeiten" opens the topic's „Thema-Einstellungen" over the console (`admin/AdminKbSettingsDialog`), without membership (a lower membership of their own does not count: the system admin rung is the higher of admin and their row); refused with a notice while the admin previews it. Leaving it (closed, or by browser Back) re-reads the KB lists, Discover, the open topic and its start page. Each row shows the publication checkup (`GET /api/admin/global-kbs/checkup`), a notice counts the topics that no longer meet it |
| `approvals` | `admin/approvals/ApprovalsSection` | Admin | Publication proposals (`Offen`/`Entschieden`, 50 per page, „Mehr laden" follows the server's cursor), the nav row counts the open ones; a row opens `ProposalDetail` (breadcrumb „Freigaben · <Thema>"; opening a submitted one takes it into review) with „Ablehnen" (reason dialog), „Fach-Review anfordern" (people picker, deadline, note) and „Annehmen und veröffentlichen" in the footer |
| `templates` | `admin/AdminTemplatesTab` | Admin | Tabs `roles` and `categories`; role-template editor = the KB role editor (`kbSettings/assistant/RoleEditorBody`, incl. rules) plus colour, enabled and default |
| `users` | `admin/AdminUsersTab` | Admin | User details (sign-in method, status, open link); „Konto anlegen" (footer, while local login is on) → create form → the setup link, shown once; edit a local account; setup/reset link; disable/enable. While the server can send mail (`GET /api/admin/users/mail-status`) the create form shows „Einladung per E-Mail senden“ once an e-mail address is entered (on by default), and the link view a „Per E-Mail senden“ footer action next to „Link kopieren“ and „Fertig“ for an account with an address (mails the link on screen, nothing new is issued). The link itself sits read-only in the body. A sent mail shows as an alert naming the address the server sent it to; a delivery failure (`email_send_failed`) shows why and that the link still works; no answer at all says the outcome is unknown and the link still works; any other refusal shows its message alone, and after `account_no_email`, `email_invalid` or `email_unavailable` the send action goes away; a link that is no longer open (`password_link_stale`) leaves only the hint to create a new one and „Fertig“. A create answer that arrives after the admin left the form opens no link view: a toast says where the invitation went, or that the setup link is in the account's action menu. Editing the address of an account with an open link says that a new address makes that link invalid (the server spends it). Admins manage users and api-users, admin and superadmin accounts only a superadmin (`utils/accountManagement.ts`). The seed accounts (`admin`, `ilias-lfassistant`) are marked „Systemkonto“ and offer only details and editing name and e-mail (enable, if one was disabled before) |
| `roles` | `admin/AdminRolesTab` | Admin | System roles, topic roles and glossary roles (read-only tables) |
| `health` | `components/admin/SystemHealthDashboard.tsx` | Admin | `ReembedSection` (superadmin) |
| `tech-reports` | `admin/techReports/TechReportsSection` | Admin | Monitoring → „Technische Meldungen“ with open-group badge. Filter by status, kind, model and time range. Open a group to review individual copies (50 per page, „Mehr laden") and save status, note and issue link. |
| `eval` | `admin/AdminEvalTab` | Superadmin | Run comparison panel |

"Admin" includes superadmin.

## Full pages

| Page | Reached from | Content |
|---|---|---|
| RAG settings (`kbSettings/KbSettingsPanel`), deprecated | Admin console → `kb-overview` → row menu „RAG-Settings", for the admin's own, shared and public topics | Tabs `settings`, `evals`, `workflow`. Loading and error states; a 403 shows „Keine Berechtigung". Choosing a workflow preset opens a change preview first; selecting a workflow node opens its inspector. The breadcrumb goes back to the admin console's KB overview. |
| Legal (`LegalPage`) | User menu → Hilfe; the login footer; the policy notice (terms and privacy, new tab) | Terms, privacy, accessibility |
| Changelog „Neuigkeiten" (`ChangelogPage`) | User menu → Hilfe; the release notes dialog („Alle Neuigkeiten ansehen"); a release notification without notes (new tab) | What each release brought, newest first, grouped by month, ten a page (`Pagination`); month chips (`PageToolbar`) filter. One notes file per release in `web/src/changelog/notes/` (written in the release prep, `scripts/draft-release-notes.sh`); a release with notes shows its headline as the notification body. |
| Release notes dialog (`ReleaseNotesDialog`) | A release notification with notes | That release's headline, date, version and text over the current view; „Alle Neuigkeiten ansehen" opens `/changelog#vYY-M-N` in a new tab; `DialogPager` pages to the previous / next release. Store `changelog/releaseNotesRequest.ts`, host `ReleaseNotesHost` in `AuthenticatedApp`, the dialog and the texts load on the first request. |

## Gates and overlays

| Element | Component | When |
|---|---|---|
| Loading screen | `LoadingFallback` in `app/AppRoot.tsx` and in `app/AuthenticatedApp.tsx` | While the sign-in split loads; during a redirect and while a lazy full page loads |
| Error screen | `components/ui/ErrorBoundary.tsx` | A render crash: full screen, with „Try Again" and „Reload Page" |
| Usage-policy notice | `components/shell/PolicyAcceptanceDialog.tsx` | The configured policy version is not accepted yet. Until the lookup answers, the signed-in app is inert (the legal pages are outside it); a failed lookup offers retry or sign-out. |
| System notice | `components/shell/SystemNotice.tsx` | Enabled with a text; a dismissible one hides once dismissed. Banner above the app, pill over the main area, or toast. |
| App update | `hooks/useSystemNoticeBanner.tsx` | A new version is waiting: an alert in the shell that applies it and reloads |
| Toasts | `components/ui/ToastStack.tsx` (the design system's `Toaster`) | Mounted above the sign-in split, so they work on both sides. Top right under the bar, newest in front; the update card and a toast-placed system notice join the same pile |
