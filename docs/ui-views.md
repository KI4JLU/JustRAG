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
| `/notifications` | `notifications` | `pages/NotificationsView.tsx` | `AppFrame` |
| `/transcription` | `transcription` | `pages/TranscriptionView.tsx` | `AppFrame` |
| `/transcription/<job>` | `transcription-result` | `pages/TranscriptionResultView.tsx` | `AppFrame` |
| `/kb/<id>` | `kb` | `components/chat/ChatView.tsx` on a new chat | `AppFrame` with a topic |
| `/c/<id>` | `chat` | `components/chat/ChatView.tsx` on that chat; the chat names its topic | `AppFrame` with a topic |
| `/kb/<id>/admin` | `global-kb-settings` | `pages/GlobalKbSettings.tsx` | Full page |
| `/terms`, `/privacy`, `/accessibility` | same as path | `pages/LegalPage.tsx` | Full page |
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
| `/kb/<id>/admin` for a user who is not a system admin | `/` |
| `/kb/<id>/admin` for a topic that is not public | `/kb/<id>` |

Signed out, the URL stays as requested and the login screen shows; the legal pages render, and
a join link is replaced with `/`.

## Signed out

| Screen | Component | Notes |
|---|---|---|
| Login | `pages/Login.tsx` | Password form when local auth or LDAP is enabled (also the fallback when provider discovery fails); SSO button when OIDC is configured. Variants: session expired, pending invite. |
| Password login | `pages/Login.tsx` on `/admin` | Forces the password form and hides SSO; the same login endpoint. Replaces the URL with `/` on success. Signed in, `/admin` is an unknown path. |
| Legal pages | `pages/LegalPage.tsx` | `/terms`, `/privacy`, `/accessibility`, linked from the login footer (`components/shell/Footer.tsx`). |
| Password setup | `pages/SetupPassword.tsx` | `/setup-password#token=…`, the setup or reset link an admin copies in the users panel. Reads the token from the fragment and clears it from the address bar, checks it (`POST /api/auth/password-setup/check`), shows whose account it is in a card (name with @username, e-mail, „Neues Konto" or „Konto aktualisieren", link expiry), then sets the password once (`POST /api/auth/password-setup`) and offers „Zur Anmeldung" (the password login on `/admin`, which shows the form also while local login is off). A second link opened in the same tab starts the page over. A missing, unknown, used or expired link, or local login switched off, shows the reason and no form; a check that got no answer (network, 429, 5xx) offers „Erneut versuchen“ with the same link. The legal links open in a new tab, so the form keeps its link. Also shown signed in: an admin may open a link in their own browser, and the page then leads back to the app („Zurück zur App“); signed in as the link's own account, that session ends with the password change and the login follows. |
| Join link | — | `/join/<token>` is captured before the router starts, kept in `sessionStorage`, and the URL replaced with `/`. After sign-in (and the AI-use notice) `useJoinInvite` resolves it and `JoinInviteDialog` (`components/shell/`) shows one of three states: invitation (Beitreten / Ablehnen), already a member (Als Favorit speichern / Thema öffnen), link revoked. Only „Beitreten" joins. |

## The shell (`AppFrame`)

`components/shell/AppChrome.tsx`. One shell for the three overview pages and the topic view, so
the sidebar stays mounted when the main area changes. Layout comes from the design system's
`AppShellLayout`. Full pages render without it.

**Sidebar**

| Part | Content |
|---|---|
| Logo | The configured app name. Inside a topic it is a button to `/`. |
| Bell | `components/notifications/NotificationBell.tsx`, between the logo and the collapse button (DS `sidebarHeaderActions`); in the collapsed rail directly under the expand button. See „Notifications" below |
| Navigation | Search (opens the palette), „Mein Wissen" (`/`), „Geteiltes Wissen" (`/shared`), „Entdecken" (`/discover`) |
| Chat history | `components/history/HistoryPanel.tsx`: filters, empty and filtered-empty states, hover previews, rename. The expanded list and collapsed icon rail both load another 20 plain chats near the bottom. Folding the history section pauses paging in the expanded list. |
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
| Rows | The files are in transcripts („Transkript 1“, …, the name is the place, so a deletion renumbers): a transcript has a „+“ that opens the file chooser for it and a trash that takes it out with its files (a job on the server is deleted there, after a question); „Weiteres Transkript hinzufügen“ adds an empty one, and the drop area and a drop on the page go to the last one. Each file is still its own job and its own result; the transcript is sent as `groupId` and `groupOrder`, joining the results of a transcript is open (see the contract). The list's header counts the files and adds up their size („Dateiliste (n)“, „Dateigröße: … gesamt“). DS `Item` per file: name, size and length (read from the file), the DS `WaveformPlayer` (compact) to listen to it before and while it runs (waveform decoded up to 50 MB per file; larger ones show placeholder bars), phase badge (Bereit, Wartet, Wird vorbereitet, Wird hochgeladen, In der Warteschlange, Wird transkribiert, Fertig, Fehlgeschlagen), a DS `Progress` while on its way (upload 2 to 40 %, the server's share to 100 %), the reason when it failed, „Erneut versuchen" (only where the browser still has the bytes) and remove (a file with a job on the server asks first and is deleted there) |
| Work | `components/transcription/queueStore.ts` runs each file: create the job, `PUT` the bytes, poll the job every 3 s. At most `maxActiveJobs` files are on their way, the rest wait. Jobs the server still has for the user come back after a reload, without their files |
| Result | A completed row has „Ergebnis öffnen“: `/transcription/<job>` (`pages/TranscriptionResultView.tsx`, `components/transcription/ResultView.tsx`), read only. The DS `WaveformPlayer` over the job's audio (fetched through axios as a `Blob`, so the session's header goes with it), its bars coloured by speaker; the text as speaker blocks (`blocks.ts`: consecutive segments of one speaker, speech without a speaker cut after a pause over 3 s or 45 s), each in a DS category colour of its speaker (nine, then again, in an order that starts calm — blue, teal, purple, orange, green — and keeps the pink for the sixth speaker) with name, `[hh:mm:ss]` (jumps the player there), play from its dot, copy. Two tabs (DS `SegmentedControl`): „Vorschau“ (below) and „Export“; „Korrekturen“ follows with editing. The preview stays mounted while the export shows, so the audio is not cut off. **Export** (`ExportPanel.tsx`): the documents on the left, starting with „Zusammenfassung“ — written by a model from a template (`SummaryPane.tsx`: the template and „Ändern“, which opens `TemplateDialog.tsx` with the built-in templates and the user's own, an own one can be deleted after a question; nothing written yet shows what the template will write („Das wird erstellt“, its section headings over grey lines) and „Zusammenfassung erstellen“; the finished summary is shown as Markdown with „Neu erstellen“; it stays while the tab changes; the chosen template is remembered in the browser) — and the others, made in the browser: „Volltext-Transkript“ (Word, PDF, Markdown or text; Word and PDF are made on demand by `docx` and `jspdf`, loaded when first used), „Untertitel“ (SRT or WebVTT, one cue per segment, a named speaker leads it), „Rohdaten (JSON)“ — and „Zusammenfassung“ shown as not available (it needs the server); on the right the preview and, under it, „Herunterladen als“ with a split button (the chevron chooses the format, the button says „Als DOCX herunterladen“) and „Kopieren“. The result is headed with the file name and the recording's language; „Als Text speichern“ downloads the text (`[hh:mm:ss] Name: text`, a paragraph per block; the first export). The player card stays at the top while the text scrolls. The block the player is in is marked (`aria-current`, tinted) and scrolled into view while it plays. The text shows at once; an audio that cannot be loaded leaves it and says so. Not finished, gone or failed to load: said, with „Erneut laden“ for an error |
| Not yet | Speaker naming and colours, correction (the „Korrekturen“ tab), history, creating and editing templates |

`VITE_TRANSCRIPTION_FAKE=1` on a dev server swaps the routes for an in-memory server
(`components/transcription/fakeApi.ts`) while the backend routes do not exist (Atlas#266).

## Overview pages

| View | Shows | Cards | Filter chips |
|---|---|---|---|
| `MyTopicsView` | Topics the user owns | `PrivateKbCard` (`KbCard.tsx`); card or list layout | „Alle", „Favoriten", „Privat", „Geteilt", categories, „+" |
| `SharedTopicsView` | Private shares plus the public topics in the user's overview | `PrivateKbCard`; card or list layout | „Alle", „Favoriten", categories, „+" |
| `DiscoverView` | The catalog (`KbCatalogPanel`): published public topics, plus staged ones the user is a member of | Catalog cards and rows | „Alle", categories, „+" |

Categories are the platform's; each user chooses which chips show.

- States on „Mein Wissen" and „Geteiltes Wissen": no topics, no filter matches, load failed
  (with retry) — `TopicsEmptyState`. The catalog has loading and empty states.
- „+" in the chip row opens `CategoryManagerModal`.
- Card actions, for users with topic-settings rights: „Einstellungen" opens the topic's settings
  on `start`, „Teilen" on `members`.
- Creating and renaming a topic use a text-entry dialog.
- Access rules: `docs/kb-access.md`.

## Topic view

Rendered for `/kb/<id>` and `/c/<id>`. While the topic resolves, the main area shows a spinner for a new chat or a transcript skeleton for a saved chat.

| Area | Component | Shown |
|---|---|---|
| Top bar | Breadcrumb „section / topic" and the topic-settings gear | Gear: users with topic-settings rights |
| Main | `components/chat/ChatView.tsx` | Always |
| Right column | `components/sources/SourcesPanel.tsx` | With `seeSources`; without it the desktop shows a locked sources control |

**Topic-settings rights** (`utils/kbAccess.ts`): the topic's owner and KB admins, superadmins, and
system admins on a public topic they hold no explicit membership in. They gate the gear, the
card actions, the first-source pencil and `?topic=`.

### Chat states

All inside `ChatView`.

| State | When |
|---|---|
| Opening a saved chat | The transcript skeleton occupies the conversation column until the requested messages arrive. |
| Saved messages unavailable | The chat URL stays open with a retry action. An empty saved chat shows the transcript and composer. |
| Start loading | A chat with no messages, no chosen role and no id, while the start page or the file availability is not known yet: skeleton and inert composer |
| Start page | A new chat: the topic's configured start — role entries, starter questions, an instruction card, input or upload-only; plain input when nothing is configured. Choosing a role can open an input, task or file step, or send its instruction at once; a file step sends after the upload. |
| No sources | A non-public topic whose file list is loaded, visible to the user and holds no completed file: sending is blocked. With `addSources` and an empty chat, the first-source prompt shows; its pencil opens the topic settings. |
| Conversation | A chat with messages. While a turn runs and neither text nor reasoning has arrived, a status line shows. |
| Editing a message | The user message's bubble becomes an inline editor |

The composer blocks sending while an attachment is uploading or has failed. Its web-search
action needs the site flag `chat_web_search_enabled`.

### Overlays in the chat

| Overlay | Opened from |
|---|---|
| Citation popover (pointer) or bottom sheet (touch) | A citation chip (`sources/CitationChip.tsx`); needs `seeCitations` |
| Citations and source side panel | The citations launcher opens the `citations` list; a chip's source action, an answer's source list or a list entry opens the `citation` tab |
| Table preview (`LocalTablePreviewDialog`) | „Maximize" on a Markdown table |
| Feedback comment popover | Rating an answer |
| Upload storage notice (`UploadStorageNoticeDialog`) | The first source upload and the first chat upload, each until accepted (stored per user and browser) |

### Dialogs opened from the topic view

| Dialog | Component | Opened from |
|---|---|---|
| Topic settings | `components/topics/KbSettingsDialog.tsx` | The gear, the first-source prompt, a topic card; `?topic=` |
| Add source | `TextSourceModal`, `CrawlModal`, `RssModal`, `ConfluenceModal` (connection, space, scope, options, confirmation), `GitRepoModal` | The sources column, with `addSources`. Confluence, git and web search need their site flags. Upload opens the system file picker or takes a drop. |
| Source details | `SourceDetailsModal` | An RSS, Confluence or git source row |
| Hover preview | `sidebar/SourceHoverPreview` | A file or synced-source row |
| Text viewer | `TextSourceViewer` (`sidebar/TextSourceModal.tsx`) | See file previews; also shows a document's extracted text |
| PDF preview | `PdfPreviewModal` | See file previews |
| Media preview | `MediaPreviewModal` | See file previews |
| Table preview | `tablePreview/TablePreviewDialog` (sheet tabs, row details) | A spreadsheet source |
| Web results | `WebResultsEditor` (full screen) | Opens when a crawl or a fast source search finishes; reopened from the crawl dialog or the sources search box. On a phone, choosing a result switches from the list to the editor. Deep research shows its progress in the sources column instead. |

**File previews** open from: a file row, an entry in a synced source's details, a search hit
(global or topic), a cited source's full view, a citation in the comparison view, a finished
composer upload, and an attachment chip on a sent message. Opening a KB file needs
`previewSources`; without it a global search hit opens the topic only, and the topic's own
search leaves such hits out. The previews' download action needs `downloadSources` of the
file's own topic (a library attachment is always downloadable). Attachments preview as PDF,
text, Markdown, image, audio or video; Word files and spreadsheets do not.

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
| `notice` | `admin/AdminSystemNoticeTab` | Admin | — |
| `kb-overview` | `components/admin/KBOverviewDashboard.tsx` | Admin | Publish (non-public topics), transfer ownership and delete by typed name (both superadmin), „RAG-Settings" (deprecated) |
| `global-kbs` | `admin/AdminGlobalKbsTab` | Admin | Take-back dialog with impact and owner picker; opens the public-topic editor |
| `templates` | `admin/AdminTemplatesTab` | Admin | Tabs `roles` and `categories`; role-template editor |
| `users` | `admin/AdminUsersTab` | Admin | User details (sign-in method, status, open link); „Konto anlegen" (footer, while local login is on) → create form → the setup link, shown once; edit a local account; setup/reset link; disable/enable. Admins manage users and api-users, admin and superadmin accounts only a superadmin (`utils/accountManagement.ts`). The seed accounts (`admin`, `ilias-lfassistant`) are marked „Systemkonto“ and offer only details and editing name and e-mail (enable, if one was disabled before) |
| `roles` | `admin/AdminRolesTab` | Admin | — |
| `health` | `components/admin/SystemHealthDashboard.tsx` | Admin | `ReembedSection` (superadmin) |
| `eval` | `admin/AdminEvalTab` | Superadmin | Run comparison panel |

"Admin" includes superadmin.

## Full pages

| Page | Reached from | Content |
|---|---|---|
| Public-topic editor (`GlobalKbSettings`) | Admin console → `global-kbs`; `/kb/<id>/admin` directly | Settings of a public topic; can open `ConfluenceModal` when Confluence is enabled. Back goes to `/`. |
| RAG settings (`kbSettings/KbSettingsPanel`), deprecated | Admin console → `kb-overview` → row menu „RAG-Settings", for the admin's own, shared and public topics | Tabs `settings`, `evals`, `workflow`. Loading and error states; a 403 shows „Keine Berechtigung". Choosing a workflow preset opens a change preview first; selecting a workflow node opens its inspector. The breadcrumb goes back to the admin console's KB overview. |
| Legal (`LegalPage`) | User menu → Hilfe; the login footer; the policy notice (terms and privacy, new tab) | Terms, privacy, accessibility |

## Gates and overlays

| Element | Component | When |
|---|---|---|
| Loading screen | `LoadingFallback` in `app/AppRoot.tsx` and in `app/AuthenticatedApp.tsx` | While the sign-in split loads; during a redirect and while a lazy full page loads |
| Error screen | `components/ui/ErrorBoundary.tsx` | A render crash: full screen, with „Try Again" and „Reload Page" |
| Usage-policy notice | `components/shell/PolicyAcceptanceDialog.tsx` | The configured policy version is not accepted yet. Until the lookup answers, the signed-in app is inert except the legal pages; a failed lookup offers retry or sign-out. |
| System notice | `components/shell/SystemNotice.tsx` | Enabled with a text; a dismissible one hides once dismissed. Banner above the app, pill over the main area, or toast. |
| App update | `hooks/useSystemNoticeBanner.tsx` | A new version is waiting: an alert in the shell that applies it and reloads |
| Toasts | `components/ui/ToastStack.tsx` (the design system's `Toaster`) | Mounted above the sign-in split, so they work on both sides. Top right under the bar, newest in front; the update card and a toast-placed system notice join the same pile |
