import { assistantTranslations } from './translations.assistant';
import { adminTranslations } from './translations.admin';
import { agentStepsTranslations } from './translations.agentSteps';
import { workflowTranslations } from './translations.workflow';
import { translatorTranslations } from './translations.translator';
import { localAccountsTranslations } from './translations.localAccounts';
import { notificationsTranslations } from './translations.notifications';
import { filesTranslations } from './translations.files';

export type Language = 'en' | 'de';

export const translations = {
    // Common
    cancel: { de: 'Abbrechen', en: 'Cancel' },
    confirm: { de: 'Bestätigen', en: 'Confirm' },
    delete: { de: 'Löschen', en: 'Delete' },
    download: { de: 'Herunterladen', en: 'Download' },
    sourceActions: { de: 'Aktionen für', en: 'Actions for' },
    fileStatusPending: { de: 'Wartet auf Verarbeitung', en: 'Waiting for processing' },
    sourceUploading: { de: 'Wird hochgeladen', en: 'Uploading' },
    error: { de: 'Fehler', en: 'Error' },
    ok: { de: 'OK', en: 'OK' },
    save: { de: 'Speichern', en: 'Save' },
    search: { de: 'Suchen', en: 'Search' },
    share: { de: 'Teilen', en: 'Share' },
    upload: { de: 'Hochladen', en: 'Upload' },
    copy: { de: 'Kopieren', en: 'Copy' },

    // Login
    loginWelcome: { de: 'Willkommen', en: 'Welcome' },
    loginSubtitle: { de: 'Melde dich an, um fortzufahren', en: 'Log in to continue' },
    username: { de: 'Benutzername', en: 'Username' },
    password: { de: 'Passwort', en: 'Password' },
    login: { de: 'Anmelden', en: 'Login' },
    sessionExpired: { de: 'Deine Sitzung ist abgelaufen. Bitte melde dich erneut an.', en: 'Your session has expired. Please sign in again.' },
    invalidCredentials: { de: 'Ungültiger Benutzername oder Passwort', en: 'Invalid username or password' },
    loginUnavailable: { de: 'Die Anmeldung ist gerade nicht möglich. Bitte versuche es später erneut.', en: 'Signing in is not possible right now. Please try again later.' },
    joinLinkLoginHint: { de: 'Melde dich an, um dem geteilten Thema beizutreten.', en: 'Sign in to join the shared topic.' },
    joinLinkJoined: { de: 'Du bist jetzt Mitglied von „{kb}"', en: 'You joined "{kb}"' },
    joinLinkInvalid: { de: 'Dieser Einladungslink ist ungültig.', en: 'This invite link is invalid.' },
    joinLinkRetry: { de: 'Der Einladungslink konnte nicht geöffnet werden. Bitte lade die Seite neu.', en: 'Could not open the invite link. Please reload the page.' },
    joinLinkFailed: { de: 'Beitritt fehlgeschlagen. Bitte öffne den Einladungslink erneut oder wende dich an die Person, die ihn geteilt hat.', en: 'Joining failed. Please open the invite link again or contact whoever shared it.' },
    // Join dialog (components/shell/JoinInviteDialog.tsx), one block per status.
    joinInviteTitle: { de: 'Einladung zu „{kb}"', en: 'Invitation to "{kb}"' },
    joinInviteEyebrowInvite: { de: 'Einladung', en: 'Invitation' },
    joinInviteEyebrowMember: { de: 'Bereits Mitglied', en: 'Already a member' },
    joinInviteEyebrowRevoked: { de: 'Link zurückgezogen', en: 'Link withdrawn' },
    joinInviteAccessTitle: { de: 'Dein Zugang: {role}', en: 'Your access: {role}' },
    joinInviteAccessView: { de: 'Du stellst Fragen an das Thema und liest die Antworten. Das Thema erscheint danach in deiner Übersicht.', en: 'You ask the topic questions and read the answers. The topic then appears in your overview.' },
    joinInviteAccessEdit: { de: 'Du stellst Fragen an das Thema und bearbeitest seine Inhalte mit. Das Thema erscheint danach in deiner Übersicht.', en: 'You ask the topic questions and help edit its content. The topic then appears in your overview.' },
    joinInviteAccessAdmin: { de: 'Du stellst Fragen an das Thema und verwaltest es, auch seine Mitglieder. Das Thema erscheint danach in deiner Übersicht.', en: 'You ask the topic questions and manage it, its members included. The topic then appears in your overview.' },
    joinInviteAccept: { de: 'Beitreten', en: 'Join' },
    joinInviteDecline: { de: 'Ablehnen', en: 'Decline' },
    joinInviteMemberTitle: { de: 'Du hast bereits Zugang als {role}', en: 'You already have access as {role}' },
    joinInviteMemberText: { de: 'Dieser Link ändert nichts an deinem Zugang.', en: 'This link does not change your access.' },
    joinInviteMemberFavoriteHint: { de: 'Speichere das Thema als Favorit, dann findest du es auch ohne den Link schnell wieder.', en: 'Save the topic as a favorite to find it again quickly without the link.' },
    joinInviteMemberIsFavorite: { de: 'Das Thema ist in deinen Favoriten.', en: 'The topic is in your favorites.' },
    joinInviteAddFavorite: { de: 'Als Favorit speichern', en: 'Save as favorite' },
    joinInviteFavoriteSaved: { de: '„{kb}" ist jetzt in deinen Favoriten', en: '"{kb}" is now in your favorites' },
    joinInviteOpen: { de: 'Thema öffnen', en: 'Open topic' },
    joinInviteRevokedTitle: { de: 'Einladung nicht mehr gültig', en: 'Invitation no longer valid' },
    joinInviteRevokedText: { de: 'Die Einladung zu diesem Thema wurde zurückgezogen. Bitte die Verantwortlichen des Themas um einen neuen Link.', en: 'The invitation to this topic has been withdrawn. Ask the topic\'s owners for a new link.' },
    joinInviteRevokedNoDetails: { de: 'Weitere Angaben zum Thema sind ohne Zugang nicht sichtbar.', en: 'Further details about the topic are not visible without access.' },

    // Accessibility
    skipToChat: { de: 'Zum Chat springen', en: 'Skip to chat' },
    skipToContent: { de: 'Zum Inhalt springen', en: 'Skip to content' },

    // App Layout
    profile: { de: 'Mein Profil', en: 'My Profile' },
    logout: { de: 'Abmelden', en: 'Logout' },

    // App shell (AppShellLayout, card KI-776).
    //
    // `home` is DELIBERATELY its own key, not the page <h1>'s `myTopics`:
    // the sidebar row and the heading are separate slots even while they
    // read alike.
    home: { de: 'Mein Wissen', en: 'My Knowledge' },
    // The „Geteiltes Wissen" view. Separate keys on purpose:
    //   - `sharedKbs` is the SIDEBAR ROW and the page <h1>. It is not
    //     `homeSharedWithMe` („Mit mir geteilt"), because that string is the
    //     overview SECTION's title and both can be on screen at once — and
    //     because the row names a place while the section names a relationship.
    //   - the empty state reuses `homeSharedWithMeEmpty`: it is the same
    //     sentence about the same absence, and two wordings for it would be a
    //     translation to keep in sync for nothing.
    sharedKbs: { de: 'Geteiltes Wissen', en: 'Shared Knowledge' },

    /* The four content views of the shell (18.09.2026).
     *
     * THE SCREENS KEEP THEIR GERMAN NAMES — „Mein Wissen", „Geteiltes Wissen"
     * — because those are what the developer called them. What is
     * new is the ENTITY: a knowledge base is a „Thema" / „topic" and its files
     * are „Quellen" / „sources" in every string a user or admin reads,
     * the admin console included.
     *
     * `home` and `sharedKbs` are kept above rather than renamed: they are the
     * same strings, still referenced by the tour and the legal footer. */
    myTopics: { de: 'Mein Wissen', en: 'My Knowledge' },
    myTopicsDescription: {
      de: 'Deine privaten Themen und Quellen. Du kannst dein Wissen jederzeit mit anderen teilen.',
      en: 'Your private topics and sources. You can share your knowledge with others at any time.',
    },
    newTopic: { de: 'Neues Thema', en: 'New topic' },

    sharedTopics: { de: 'Geteiltes Wissen', en: 'Shared Knowledge' },
    sharedTopicsDescription: {
      de: 'Themen, die andere mit dir oder deinen Gruppen geteilt haben, und öffentliche Themen, die du abonniert hast.',
      en: 'Topics other people have shared with you or with your groups, and public topics you subscribed to.',
    },

    /* The empty state of „Geteiltes Wissen", as a heading and a line under it.
     * Two keys rather than one string with a newline: the heading is rendered
     * as an element of its own, and a `\n` in a translation cannot carry that.
     * It replaces `homeSharedWithMeEmpty`, which stated the absence („Dir wurde
     * noch keine Knowledge Base freigegeben.") where this states the way out —
     * the page now offers an action, so the empty state names it. */

    /* The empty state of „Geteiltes Wissen", as a heading and a line under it.
     * Two keys rather than one string with a newline: the heading is rendered
     * as an element of its own, and a `\n` in a translation cannot carry that.
     *
     * The body names sharing, which this page deliberately offers no control
     * for: sharing a topic adds it to somebody ELSE's „Geteiltes Wissen", so a
     * button here would be an action with no visible result. The sentence
     * points at „Mein Wissen", where the share control lives on the card. */
    /* The tile on „Geteiltes Wissen". It NAVIGATES — to „Entdecken" — rather
     * than creating anything, which is why it is „hinzufügen" and not „neu":
     * there is nothing this page can create. A „Wissen teilen" tile was tried
     * in this slot first and removed, because sharing a topic adds it to
     * somebody else's list; going to the catalog is the one thing a user can do
     * from here that ends with a new topic in front of them. */
    addTopic: { de: 'Thema hinzufügen', en: 'Add topic' },

    /* What a topic page shows while it has no cards: a heading and a line,
     * two keys each because the heading is an element of its own. */
    myTopicsEmptyTitle: { de: 'Noch keine eigenen Themen', en: 'No topics of your own yet' },
    myTopicsEmptyBody: {
      de: 'Lege ein Thema an, füge Quellen hinzu und stelle Fragen dazu.',
      en: 'Create a topic, add sources and ask questions about them.',
    },
    sharedTopicsEmptyTitle: { de: 'Noch nichts geteilt', en: 'Nothing shared yet' },
    sharedTopicsEmptyBody: {
      de: 'Hier erscheinen Themen, die andere mit dir teilen, und öffentliche Themen, die du hinzufügst.',
      en: 'Topics other people share with you and public topics you add appear here.',
    },
    topicsFilterEmptyTitle: { de: 'Keine Themen in diesem Filter', en: 'No topics in this filter' },
    topicsFilterEmptyBody: {
      de: 'Wähle einen anderen Filter oder zeige alle Themen an.',
      en: 'Choose another filter or show all topics.',
    },
    topicsFilterShowAll: { de: 'Alle Themen anzeigen', en: 'Show all topics' },
    topicsLoadFailedTitle: { de: 'Themen konnten nicht geladen werden', en: 'Topics could not be loaded' },
    topicsLoadFailedBody: {
      de: 'Prüfe deine Verbindung und versuche es erneut.',
      en: 'Check your connection and try again.',
    },
    topicsLoadRetry: { de: 'Erneut versuchen', en: 'Try again' },

    /* The filter chip row above every view's list (migration 0077). */
    filterAll: { de: 'Alle', en: 'All' },
    filterFavorites: { de: 'Favoriten', en: 'Favorites' },
    /* „Mein Wissen" only. The words match the card badge's own two states
       (`visibilityPersonal` / `visibilityShared`) deliberately — the chip and
       the badge describe the same fact, so they say the same word. */
    filterPersonal: { de: 'Privat', en: 'Private' },
    filterShared: { de: 'Geteilt', en: 'Shared' },
    manageCategories: { de: 'Kategorien verwalten', en: 'Manage categories' },
    manageCategoriesTitle: { de: 'Kategorien verwalten', en: 'Manage categories' },
    manageCategoriesBody: {
      de: 'Die Kategorien der Plattform. Was du im Filter nicht brauchst, blendest du aus.',
      en: 'The platform\'s categories. Hide what you don\'t need in the filter.',
    },
    noCategoriesYet: { de: 'Noch keine Kategorien vorhanden.', en: 'No categories yet.' },
    categoryInFilter: { de: 'Im Filter', en: 'In filter' },
    showCategoryInFilter: { de: '{name} im Filter anzeigen', en: 'Show {name} in the filter' },
    newCategoryError: {
      de: 'Kategorie konnte nicht angelegt werden. Gibt es sie schon?',
      en: 'Could not create the category. Does it already exist?',
    },
    filterTopics: { de: 'Themen filtern', en: 'Filter topics' },
    viewMode: { de: 'Ansicht', en: 'View' },
    viewModeCards: { de: 'Karten', en: 'Cards' },
    viewModeList: { de: 'Liste', en: 'List' },

    /* The star on a topic card. Two labels, because the control's accessible
     * name has to say what pressing it DOES — a single „Favorit" would leave a
     * screen-reader user guessing which way it goes. */
    addFavorite: { de: 'Zu Favoriten hinzufügen', en: 'Add to favorites' },
    removeFavorite: { de: 'Aus Favoriten entfernen', en: 'Remove from favorites' },
    favoriteError: {
      de: 'Favorit konnte nicht gespeichert werden.',
      en: 'Could not save the favorite.',
    },
    topicOrderSaveError: {
      de: 'Die Reihenfolge konnte nicht gespeichert werden.',
      en: 'Could not save the order.',
    },

    /* The section heading for the global half. „Global sichtbar" and not
     * „Öffentlich": a public topic is visible to everyone signed in, not to the
     * open internet, and „öffentlich" would promise the second. */
    globallyVisible: { de: 'Global sichtbar', en: 'Globally visible' },

    discoverTopics: { de: 'Entdecken', en: 'Discover' },
    discoverTopicsDescription: {
      de: 'Entdecke Themen, die von Mitgliedern der JLU für alle bereitgestellt wurden.',
      en: 'Discover topics that JLU members have made available to everyone.',
    },

    /* The type label of an existing `research` result. The `research` key is
     * the Studio's action label („Bericht erstellen") and reads wrong there. */
    artifactTypeResearch: { de: 'Bericht', en: 'Report' },
    // The three chrome labels AppShellLayout would otherwise render with its
    // German defaults.
    mainNavigation: { de: 'Hauptnavigation', en: 'Main navigation' },
    navigation: { de: 'Navigation', en: 'Navigation' },

    /* The narrow-screen tab bar (design-system 0.30.0).
     *
     * `openNavigation` is GONE with the drawer it opened. Below `lg` the shell
     * no longer overlays a modal copy of the sidebar — it shows one area at a
     * time and switches between them with a `BottomTabBar`, so the nav column
     * is reached by selecting its tab, not by opening anything. Two tabs here
     * because this app has two areas: the nav column and the page. */
    navigationTab: { de: 'Navigation', en: 'Navigation' },
    contentTab: { de: 'Inhalt', en: 'Content' },

    /* The two labels of the sidebar's minimise toggle (card KI-789).
     *
     * `Sidebar` owns that toggle and names it from whichever of the pair
     * matches the CURRENT state — `collapseNavigation` while the column is
     * wide (pressing it minimises), `expandNavigation` while it is minimised.
     * Both are passed because the design system's defaults are German, and a
     * control whose accessible name stays German in an English session is the
     * exact gap KI-788 had to fix for `ThemeToggle` after the fact. It is free
     * to avoid here.
     *
     * THE GERMAN STRINGS ARE THE DESIGN SYSTEM'S OWN DEFAULTS, byte for byte
     * („Navigation einklappen" / „Navigation ausklappen", sidebar.tsx) — same
     * rule the four `ThemeToggle` keys above follow, so a German session reads
     * exactly what the component would have rendered on its own. */
    collapseNavigation: { de: 'Navigation einklappen', en: 'Collapse navigation' },
    expandNavigation: { de: 'Navigation ausklappen', en: 'Expand navigation' },
    /* Desktop app title bar: history buttons (a browser has its own). */
    historyBack: { de: 'Zurück', en: 'Back' },
    historyForward: { de: 'Vor', en: 'Forward' },

    /* The DS `ThemeToggle`'s four labels (card KI-788).
     *
     * They exist because design-system 0.26.0 closed gap `nhyfbxcfggpr` by
     * DELETION, not by forwarding: `AppShellLayout` no longer renders a
     * `ThemeToggle` of its own, so the consumer constructs the component and
     * can finally pass its labels. Until then the control was German in an
     * English session too (since KI-776), which is the bug these four keys
     * fix.
     *
     * THE GERMAN STRINGS ARE THE DESIGN SYSTEM'S OWN DEFAULTS, byte for byte
     * ("Farbschema" / "Helles Design" / "Systemdesign" / "Dunkles Design").
     * Deliberate: a German session must render exactly what it rendered
     * before this card, so any diff a reviewer or a story sees in DE is a
     * real change rather than a re-wording. The English side is the new half.
     *
     * `colorScheme` names the whole `role="group"`; the other three name its
     * three option buttons, in the group's own DOM order. */
    colorScheme: { de: 'Farbschema', en: 'Colour scheme' },
    themeLight: { de: 'Helles Design', en: 'Light theme' },
    themeSystem: { de: 'Systemdesign', en: 'System theme' },
    themeDark: { de: 'Dunkles Design', en: 'Dark theme' },
    settings: { de: 'Einstellungen', en: 'Settings' },
    settingsSearch: { de: 'Einstellungen suchen', en: 'Search settings' },
    settingsNoMatch: { de: 'Keine Treffer', en: 'No matches' },
    settingsGeneral: { de: 'Allgemein', en: 'General' },
    settingsProfile: { de: 'Profil', en: 'Profile' },
    settingsChat: { de: 'Chat', en: 'Chat' },
    settingsConnectors: { de: 'Konnektoren', en: 'Connectors' },
    connectorApiKeysUnavailable: { de: 'Nur für API-Nutzer und Administratoren verfügbar.', en: 'Available to API users and administrators only.' },
    connectorConfluenceUnavailable: { de: 'Von der Administration nicht aktiviert.', en: 'Not enabled by the administrators.' },
    connectorDisabled: { de: 'Deaktiviert', en: 'Disabled' },
    appearance: { de: 'Darstellung', en: 'Appearance' },
    contrast: { de: 'Kontrast', en: 'Contrast' },
    contrastNormal: { de: 'Standard', en: 'Standard' },
    contrastMedium: { de: 'Mittel', en: 'Medium' },
    contrastMore: { de: 'Hoch', en: 'High' },
    accentColor: { de: 'Akzentfarbe', en: 'Accent colour' },
    colorsLabel: { de: 'Farben', en: 'Colours' },
    colorsReduced: { de: 'Reduziert', en: 'Reduced' },
    accent_standard: { de: 'Standard', en: 'Default' },
    accent_teal: { de: 'Türkis', en: 'Teal' },
    accent_violet: { de: 'Violett', en: 'Violet' },
    accent_green: { de: 'Grün', en: 'Green' },
    accent_rose: { de: 'Rosé', en: 'Rose' },
    accent_amber: { de: 'Bernstein', en: 'Amber' },
    languageLabel: { de: 'Sprache', en: 'Language' },
    themeSystemShort: { de: 'System', en: 'System' },
    themeLightShort: { de: 'Hell', en: 'Light' },
    themeDarkShort: { de: 'Dunkel', en: 'Dark' },
    role: { de: 'Rolle', en: 'Role' },
    switchToDark: { de: 'Wechsle zum Dunkel-Modus', en: 'Switch to Dark Mode' },
    switchToLight: { de: 'Wechsle zum Hell-Modus', en: 'Switch to Light Mode' },

    // Knowledge Base View
    uploadFile: { de: 'Datei hochladen', en: 'Upload File' },
    uploading: { de: 'Wird hochgeladen...', en: 'Uploading...' },
    noSources: { de: 'Noch keine Quellen. Lade eine Datei hoch oder nutze die Internet-Tools.', en: 'No sources yet. Upload a file or use web tools.' },
    backToOverview: { de: 'Zurück', en: 'Back' },

    // Empty-state acquisition flow (§7)
    emptyAddFirstSourceTitle: { de: 'Füge deine erste Quelle hinzu', en: 'Add your first source' },
    emptyAddFirstSourceSubtitle: { de: 'Lade ein Dokument hoch oder hol dir Inhalte aus dem Web — danach kannst du Fragen stellen.', en: 'Upload a document or pull in content from the web — then you can start asking questions.' },
    dropzoneTitle: { de: 'Dateien hierher ziehen', en: 'Drag files here' },
    dropzoneTypes: { de: 'Dokumente, Präsentationen, Tabellen, Bilder, Audio und Textdateien, bis 500 MB', en: 'Documents, presentations, spreadsheets, images, audio and text files, up to 500 MB' },
    chatDisabledNoSources: { de: 'Füge zuerst eine Quelle hinzu, um zu chatten.', en: 'Add a source first to start chatting.' },
    addSourceCta: { de: 'Quelle hinzufügen', en: 'Add source' },

    // Web Tools
    addSources: { de: 'Quellen hinzufügen', en: 'Add Sources' },
    addInternetSources: { de: 'Internet Quellen hinzufügen', en: 'Add Internet Sources' },
    websearchDesc: { de: 'Durchsuche das Web und füge relevante Ergebnisse als Quellen hinzu.', en: 'Search the web and add relevant results as sources.' },
    searchMode: { de: 'Suchmodus', en: 'Search mode' },
    websearchFast: { de: 'Schnell', en: 'Fast' },
    websearchDeep: { de: 'Tiefgehend', en: 'Deep' },
    crawlDesc: { de: 'Crawle eine Website und extrahiere Inhalte von mehreren Seiten.', en: 'Crawl a website and extract content from multiple pages.' },
    rssDesc: { de: 'Abonniere einen RSS-Feed, um automatisch neue Inhalte als Quellen hinzuzufügen.', en: 'Subscribe to an RSS feed to automatically add new content as sources.' },
    rssFetchFullText: { de: 'Vollständigen Artikeltext von der verlinkten Seite abrufen', en: 'Fetch full article text from the linked page' },
    rssFetchFullTextHint: { de: 'Lädt die verlinkte Seite und indexiert deren vollständigen Inhalt statt nur der Feed-Zusammenfassung.', en: 'Fetches the linked page and indexes its full content instead of just the feed summary.' },
    websearch: { de: 'Websearch', en: 'Websearch' },
    crawl: { de: 'Crawl', en: 'Crawl' },
    research: { de: 'Bericht erstellen', en: 'Create Report' },
    searchResults: { de: 'Suchergebnisse', en: 'Search Results' },
    foundPages: { de: 'Gefundene Seiten', en: 'Found Pages' },
    selectAll: { de: 'Alle auswählen', en: 'Select All' },
    deselectAll: { de: 'Alle abwählen', en: 'Deselect All' },
    addToSources: { de: 'Zu Quellen hinzufügen', en: 'Add to Sources' },
    startWebsearch: { de: 'Websearch starten', en: 'Start Websearch' },
    websearchFastTitle: { de: 'Schnelle Suche', en: 'Fast search' },
    websearchFastHint: { de: 'Treffer zum Übernehmen', en: 'Results to add' },
    websearchDeepTitle: { de: 'Tiefe Recherche', en: 'Deep research' },
    websearchDeepHint: { de: 'Ausführlicher Bericht mit Quellen', en: 'In-depth report with sources' },
    startCrawl: { de: 'Crawl starten', en: 'Start Crawl' },
    startResearch: { de: 'Bericht erstellen', en: 'Create Report' },
    enterSearchTerm: { de: 'Suchbegriff eingeben...', en: 'Enter search term...' },
    enterTopic: { de: 'Recherchethema eingeben...', en: 'Enter research topic...' },
    results: { de: 'Ergebnisse', en: 'Results' },
    maxPages: { de: 'Max Pages', en: 'Max Pages' },

    // RSS Feeds
    rss: { de: 'RSS', en: 'RSS' },
    rssFeed: { de: 'RSS-Feed', en: 'RSS Feed' },
    rssFeeds: { de: 'RSS-Feeds', en: 'RSS Feeds' },
    addRssFeed: { de: 'RSS-Feed abonnieren', en: 'Subscribe RSS Feed' },
    enterFeedUrl: { de: 'Feed-URL eingeben', en: 'Enter feed URL' },
    subscribe: { de: 'Abonnieren', en: 'Subscribe' },
    syncNow: { de: 'Synchronisieren', en: 'Sync' },
    // The schedule in one word, next to the last-sync time ("Zuletzt synchronisiert … (manuell)").
    syncModeManual: { de: 'manuell', en: 'manual' },
    syncModeDaily: { de: 'täglich', en: 'daily' },
    syncModeWeekly: { de: 'wöchentlich', en: 'weekly' },
    pollNow: { de: 'Jetzt abfragen', en: 'Poll Now' },
    paused: { de: 'Pausiert', en: 'Paused' },
    active: { de: 'Aktiv', en: 'Active' },
    lastPolled: { de: 'Zuletzt abgefragt', en: 'Last Polled' },
    items: { de: 'Einträge', en: 'Items' },
    feedError: { de: 'Feed-Fehler', en: 'Feed Error' },
    // File ingestion errors + retry
    retrySource: { de: 'Erneut verarbeiten', en: 'Retry' },
    retryAllFailed: { de: 'Fehlgeschlagene erneut verarbeiten', en: 'Retry failed' },
    // Visible label of the bulk-retry button; the count follows it. The long
    // form above stays as its tooltip.
    retryAllFailedShort: { de: 'Erneut versuchen', en: 'Retry all' },
    retryRequestFailed: { de: 'Die fehlgeschlagene Quelle konnte nicht neu verarbeitet werden. Bitte versuche es später erneut.', en: 'The failed source could not be processed again. Please try again later.' },
    retryAllRequestFailed: { de: 'Die fehlgeschlagenen Quellen konnten nicht neu verarbeitet werden. Bitte versuche es später erneut.', en: 'The failed sources could not be processed again. Please try again later.' },
    fileErrorUnsupportedType: { de: 'Dieses Dateiformat wird nicht unterstützt.', en: 'This file format is not supported.' },
    fileErrorParse: { de: 'Die Quelle konnte nicht gelesen werden. Sie ist möglicherweise beschädigt.', en: 'The source could not be read. It may be damaged.' },
    fileErrorEmbedding: { de: 'Die Quelle konnte nicht durchsuchbar gemacht werden, weil ein Dienst nicht erreichbar war. Versuche es später erneut.', en: 'The source could not be made searchable because a service was unavailable. Please try again later.' },
    fileErrorCanceled: { de: 'Die Verarbeitung wurde unterbrochen. Versuche es erneut.', en: 'Processing was interrupted. Please try again.' },
    fileErrorProcessing: { de: 'Die Verarbeitung ist fehlgeschlagen. Versuche es erneut.', en: 'Processing failed. Please try again.' },
    fileErrorTimeout: { de: 'Die Verarbeitung hat zu lange gedauert. Versuche es erneut.', en: 'Processing took too long. Please try again.' },
    fileErrorQueue: { de: 'Die Quelle konnte nicht zur Verarbeitung eingeplant werden. Versuche es erneut.', en: 'The source could not be scheduled for processing. Please try again.' },
    fileErrorUnknown: { de: 'Bei der Verarbeitung ist etwas schiefgelaufen. Versuche es erneut.', en: 'Something went wrong while processing. Please try again.' },
    ingestStageParse: { de: 'Dokument wird gelesen', en: 'Parsing document' },
    ingestStageTabular: { de: 'Tabellen werden importiert', en: 'Importing tables' },
    ingestStageEnrich: { de: 'Kontext wird erzeugt', en: 'Generating context enrichment' },
    ingestStageEmbed: { de: 'Embeddings werden erzeugt', en: 'Generating embeddings' },
    ingestStageKg: { de: 'Wissensgraph wird erzeugt', en: 'Generating knowledge graph' },
    ingestStageHype: { de: 'Fragen werden erzeugt', en: 'Generating questions' },
    ingestStageRaptor: { de: 'Zusammenfassungen werden erstellt', en: 'Building summary tree' },
    ingestStageGeneric: { de: 'Wird verarbeitet', en: 'Processing' },
    // Spreadsheet source preview (components/tablePreview): the ingested SQL tables
    tabularIngesting: { de: 'Die Quelle wird noch verarbeitet. Die Tabellenvorschau erscheint hier, sobald die Verarbeitung abgeschlossen ist.', en: 'This source is still being processed. The table preview will appear here once processing has finished.' },
    tabularIngestFailed: { de: 'Die Quelle konnte nicht verarbeitet werden, daher gibt es keine Tabellenvorschau.', en: 'This source could not be processed, so there is no table preview.' },
    tabularNoPreview: { de: 'Für diese Quelle gibt es keine Tabellenvorschau. Lade sie herunter, um sie anzusehen.', en: 'There is no table preview for this source. Download it to view it.' },
    previewPdfSubtitle: { de: 'PDF · nur Lesen', en: 'PDF · read-only' },
    previewPdfPageSingle: { de: 'Seite {page} von {total}', en: 'Page {page} of {total}' },
    previewPdfGoToPage: { de: 'Seite', en: 'Page' },
    previewPdfSubtitlePages: { de: 'PDF · {pages} · nur Lesen', en: 'PDF · {pages} · read-only' },
    previewPageOne: { de: '1 Seite', en: '1 page' },
    previewPagesMany: { de: '{count} Seiten', en: '{count} pages' },
    previewMarkdownSubtitle: { de: 'Markdown · nur Lesen', en: 'Markdown · read-only' },
    previewTextSubtitle: { de: 'Text · nur Lesen', en: 'Text · read-only' },
    previewWebSubtitle: { de: 'Webseite · nur Lesen', en: 'Web page · read-only' },
    previewRssItemSubtitle: { de: 'RSS-Meldung · nur Lesen', en: 'RSS item · read-only' },
    previewConfluencePageSubtitle: { de: 'Confluence-Seite · nur Lesen', en: 'Confluence page · read-only' },
    previewNewTextSubtitle: { de: 'Markdown · neue Quelle', en: 'Markdown · new source' },
    editorCount: { de: '{words} Wörter · {characters} Zeichen', en: '{words} words · {characters} characters' },
    previewDocumentSubtitle: { de: '{kind} · extrahierter Text · nur Lesen', en: '{kind} · extracted text · read-only' },
    previewImageSubtitle: { de: 'Bild · nur Lesen', en: 'Image · read-only' },
    previewAudioSubtitle: { de: 'Audio · nur Lesen', en: 'Audio · read-only' },
    previewVideoSubtitle: { de: 'Video · nur Lesen', en: 'Video · read-only' },
    previewLoading: { de: 'Vorschau wird geladen…', en: 'Loading preview…' },
    previewFit: { de: 'Einpassen', en: 'Fit' },
    previewCopyImage: { de: 'Bild kopieren', en: 'Copy image' },
    previewImageCopied: { de: 'Kopiert', en: 'Copied' },
    tpSubtitle: { de: '{kind} · {sheets} · als SQL-Tabellen indexiert · nur Lesen', en: '{kind} · {sheets} · indexed as SQL tables · read-only' },
    tpSheetsOne: { de: '1 Blatt', en: '1 sheet' },
    tpSheetsMany: { de: '{count} Blätter', en: '{count} sheets' },
    tpDownloadOriginal: { de: 'Original herunterladen', en: 'Download original' },
    tpSheets: { de: 'Tabellenblätter', en: 'Sheets' },
    tpPrevSheets: { de: 'Vorherige Tabellenblätter', en: 'Previous sheets' },
    tpNextSheets: { de: 'Weitere Tabellenblätter', en: 'More sheets' },
    tpHiddenSheetHidden: { de: '1 ausgeblendetes Blatt verborgen', en: '1 hidden sheet not shown' },
    tpHiddenSheetsHidden: { de: '{count} ausgeblendete Blätter verborgen', en: '{count} hidden sheets not shown' },
    tpHiddenSheetShown: { de: '1 ausgeblendetes Blatt sichtbar', en: '1 hidden sheet shown' },
    tpHiddenSheetsShown: { de: '{count} ausgeblendete Blätter sichtbar', en: '{count} hidden sheets shown' },
    tpOpenLookup: { de: 'Verknüpft mit Blatt „{sheet}“ – öffnen', en: 'Linked to sheet “{sheet}” – open' },
    tpOpenLookupInferred: { de: 'Vermutlich verknüpft mit Blatt „{sheet}“ – öffnen', en: 'Probably linked to sheet “{sheet}” – open' },
    tpLookupInferred: { de: 'vermutet', en: 'inferred' },
    tpSearchPlaceholder: { de: 'In {count} Zeilen suchen …', en: 'Search {count} rows …' },
    tpSearchLabel: { de: 'Tabelle durchsuchen', en: 'Search the table' },
    tpView: { de: 'Ansicht', en: 'View' },
    tpViewCustomised: { de: 'angepasst', en: 'customised' },
    tpViewShow: { de: 'Anzeigen', en: 'Show' },
    tpViewEmptyRows: { de: 'Leere Zeilen anzeigen', en: 'Show empty rows' },
    tpViewEmptyCols: { de: 'Leere Spalten anzeigen', en: 'Show empty columns' },
    tpDetails: { de: 'Zeilendetails', en: 'Row details' },
    tpDetailsInline: { de: 'Unter der Zeile', en: 'Below the row' },
    tpDetailsPanel: { de: 'Seitenleiste', en: 'Side panel' },
    tpTableLabel: { de: 'Tabelle {sheet}', en: 'Table {sheet}' },
    tpRowNumber: { de: 'Zeile', en: 'Row' },
    tpSortHint: { de: '{name} · {type} · klicken zum Sortieren', en: '{name} · {type} · click to sort' },
    tpTypeNumber: { de: 'Zahl', en: 'Number' },
    tpTypeText: { de: 'Text', en: 'Text' },
    tpColumnEmpty: { de: 'leer', en: 'empty' },
    tpNull: { de: 'leer', en: 'empty' },
    tpNullDetail: { de: 'leer (NULL)', en: 'empty (NULL)' },
    tpNoRows: { de: 'Keine Zeilen gefunden.', en: 'No rows found.' },
    tpNoRowsFor: { de: 'Keine Zeilen gefunden für „{q}“.', en: 'No rows found for “{q}”.' },
    tpLoadMore: { de: 'Weitere Zeilen laden ({shown} von {total})', en: 'Load more rows ({shown} of {total})' },
    tpSource: { de: 'Quelle: Blatt „{sheet}“ · SQL-Zeile {row}', en: 'Source: sheet “{sheet}” · SQL row {row}' },
    tpCopyJson: { de: 'JSON', en: 'JSON' },
    tpCopyMarkdown: { de: 'Markdown', en: 'Markdown' },
    tpRowOf: { de: 'Zeile {n} von {total}', en: 'Row {n} of {total}' },
    tpPrevRow: { de: 'Vorherige Zeile', en: 'Previous row' },
    tpNextRow: { de: 'Nächste Zeile', en: 'Next row' },
    tpCloseDetails: { de: 'Details schließen', en: 'Close details' },
    tpFooterCounts: { de: '{shown} von {total} Zeilen · {cols} von {allCols} Spalten', en: '{shown} of {total} rows · {cols} of {allCols} columns' },
    tpKeysSelect: { de: 'Zeile wählen', en: 'select row' },
    tpKeysClose: { de: 'schließen', en: 'close' },
    tpKeysSort: { de: 'Spaltenkopf klicken zum Sortieren', en: 'click a column header to sort' },
    tabularLoadError: { de: 'Tabelle konnte nicht geladen werden', en: 'Could not load the table' },
    // Tables in AI answers (MarkdownTable) and their preview (LocalTablePreviewDialog)
    mdTableDownloadXlsx: { de: 'Als Excel (.xlsx) herunterladen', en: 'Download .xlsx' },
    mdTableMaximize: { de: 'Tabelle maximieren', en: 'Maximize table' },
    mdTableRowsOne: { de: '1 Zeile', en: '1 row' },
    mdTableRowsMany: { de: '{count} Zeilen', en: '{count} rows' },
    mdTableColsOne: { de: '1 Spalte', en: '1 column' },
    mdTableColsMany: { de: '{count} Spalten', en: '{count} columns' },
    ltpTitle: { de: 'Tabelle aus der Antwort', en: 'Table from the answer' },
    ltpSubtitle: { de: '{rows} · {cols} · nur Lesen', en: '{rows} · {cols} · read-only' },
    ltpSheetName: { de: 'Antwort', en: 'Answer' },
    ltpSource: { de: 'Zeile {row} der Tabelle in der Antwort', en: 'Row {row} of the table in the answer' },
    ltpColumn: { de: 'Spalte', en: 'Column' },
    ltpFooterCounts: { de: '{shown} von {total} Zeilen · {cols} Spalten', en: '{shown} of {total} rows · {cols} columns' },
    resume: { de: 'Fortsetzen', en: 'Resume' },
    pause: { de: 'Pausieren', en: 'Pause' },
    deleteRssFeedConfirm: { de: 'Der Feed und alle zugehörigen Quellen werden gelöscht.', en: 'The feed and all associated sources will be deleted.' },
    rssFeedAdded: { de: 'RSS-Feed hinzugefügt', en: 'RSS feed added' },
    rssFeedDeleted: { de: 'RSS-Feed gelöscht', en: 'RSS feed deleted' },
    rssFeedUpdated: { de: 'RSS-Feed aktualisiert', en: 'RSS feed updated' },
    rssPollTriggered: { de: 'Abfrage gestartet', en: 'Poll triggered' },
    rssFeedAddFailed: { de: 'Der RSS-Feed konnte nicht hinzugefügt werden.', en: 'Could not add the RSS feed.' },
    rssFeedUpdateFailed: { de: 'Der RSS-Feed konnte nicht geändert werden.', en: 'Could not update the RSS feed.' },
    rssFeedDeleteFailed: { de: 'Der RSS-Feed konnte nicht entfernt werden.', en: 'Could not remove the RSS feed.' },
    rssPollFailed: { de: 'Die Abfrage des RSS-Feeds konnte nicht gestartet werden.', en: 'Could not start polling the RSS feed.' },
    rssFeedSyncError: { de: 'Der RSS-Feed konnte nicht abgerufen werden. Prüfe die Adresse oder versuche es später erneut.', en: 'The RSS feed could not be fetched. Check the address or try again later.' },
    sourceEntriesProcessing: { de: '{count} Einträge in Verarbeitung', en: '{count} entries processing' },
    rssViewEntries: { de: 'Einträge anzeigen', en: 'View entries' },
    rssNoEntries: { de: 'Keine Einträge', en: 'No entries' },
    sourceSyncingEntries: { de: 'Synchronisierung läuft …', en: 'Syncing …' },
    sourceStatus: { de: 'Status', en: 'Status' },
    sourceEntry: { de: 'Eintrag', en: 'Entry' },
    wizardNext: { de: 'Weiter', en: 'Next' },
    chatDropFiles: { de: 'Dateien hier ablegen', en: 'Drop files here' },
    columnActions: { de: 'Aktionen', en: 'Actions' },
    sourceKindRss: { de: 'RSS-Feed', en: 'RSS feed' },
    sourceKindConfluence: { de: 'Confluence-Bereich', en: 'Confluence space' },
    sourceKindGit: { de: 'Git-Repository', en: 'Git repository' },
    sourceKindCrawl: { de: 'Web-Crawl', en: 'Web crawl' },
    sourceKindWebPage: { de: 'Webseite', en: 'Web page' },
    webSourceSyncError: { de: 'Die Seiten konnten nicht neu abgerufen werden.', en: 'The pages could not be fetched again.' },
    webSourceUpdated: { de: 'Webquelle aktualisiert', en: 'Web source updated' },
    webSourceUpdateFailed: { de: 'Die Webquelle konnte nicht geändert werden.', en: 'Could not update the web source.' },
    webSourceDeleteFailed: { de: 'Die Webquelle konnte nicht entfernt werden.', en: 'Could not remove the web source.' },
    webSourceSyncTriggered: { de: 'Seiten werden neu abgerufen', en: 'Fetching the pages again' },
    webSourceSyncFailed: { de: 'Das Neu-Abrufen konnte nicht gestartet werden.', en: 'Could not start fetching the pages again.' },
    webSourceSyncNow: { de: 'Jetzt neu abrufen', en: 'Fetch again now' },
    webSourceSyncing: { de: 'Die Webquelle wird gerade abgerufen. Pausiere oder setze sie fort, wenn der Abruf fertig ist.', en: 'The web source is being fetched right now. Pause or resume it once the fetch is done.' },
    webSourcePaused: { de: 'Die Webquelle ist pausiert. Setze sie fort, um ihre Seiten neu abzurufen.', en: 'The web source is paused. Resume it to fetch its pages again.' },
    entryStatusCompleted: { de: 'Verarbeitet', en: 'Processed' },
    entryStatusProcessing: { de: 'In Verarbeitung', en: 'Processing' },
    entryStatusPending: { de: 'Wartet', en: 'Waiting' },
    entryStatusError: { de: 'Fehlgeschlagen', en: 'Failed' },
    nextRun: { de: 'Nächste', en: 'Next' },
    dialogMaximize: { de: 'Vergrößern', en: 'Enlarge' },
    dialogRestore: { de: 'Verkleinern', en: 'Shrink' },
    sourceDetails: { de: 'Details anzeigen', en: 'Show details' },
    rssDeleteEntry: { de: 'Eintrag löschen?', en: 'Delete entry?' },
    rssDeleteEntryConfirm: { de: 'Der Eintrag wird gelöscht. Er kann beim nächsten Abruf wieder erscheinen.', en: 'The entry will be deleted. It may reappear on the next poll.' },
    invalidFeedUrl: { de: 'Ungültige Feed-URL', en: 'Invalid feed URL' },

    // Chat Area
    proSearch: { de: 'Pro-Suche', en: 'Pro Search' },
    aiProvider: { de: 'KI-PROVIDER', en: 'AI PROVIDER' },
    chatModel: { de: 'CHAT-MODELL', en: 'CHAT MODEL' },
    embeddingModel: { de: 'EMBEDDING-MODELL', en: 'EMBEDDING MODEL' },
    rerankModel: { de: 'RERANK-MODELL', en: 'RERANK MODEL' },
    ttsModel: { de: 'TTS-MODELL', en: 'TTS MODEL' },
    promptSuggestions: { de: 'Vorschläge', en: 'Suggestions' },
    promptSuggestionsLoading: { de: 'Vorschläge werden geladen', en: 'Loading suggestions' },
    promptSuggestionsHint: { de: 'Fragevorschläge unter dem Eingabefeld eines neuen Chats.', en: 'Suggested questions under the input of a new chat.' },
    followUpsHint: { de: 'Anschlussfragen zur letzten Antwort über dem Eingabefeld.', en: 'Follow-up questions on the latest answer, above the input.' },
    autoScrollLabel: { de: 'Antworttext automatisch scrollen', en: 'Autoscroll' },
    autoScrollHint: { de: 'Folgt einer entstehenden Antwort bis zum Ende. Aus: Die Frage bleibt oben stehen, die Antwort wächst darunter.', en: 'Follows an answer while it is being written. Off: the question stays at the top and the answer grows below it.' },
    chatWidthLabel: { de: 'Chatbreite', en: 'Chat width' },
    chatWidthHint: { de: 'Legt fest, wie breit Nachrichten und Eingabefeld auf großen Bildschirmen werden.', en: 'Sets how wide messages and the composer can grow on large screens.' },
    chatWidthComfortable: { de: 'Komfortabel (Standard)', en: 'Comfortable (default)' },
    chatWidthWide: { de: 'Breit', en: 'Wide' },
    chatWidthFull: { de: 'Voll', en: 'Full' },
    kbHeaderDefault: { de: 'Frage mich alles, was du über deine Quellen wissen möchtest. Ich kann dir helfen, Zusammenfassungen zu erstellen, Informationen zu finden und Ideen zu synthetisieren.', en: 'Ask me anything about your sources. I can help you summarize, find information, and synthesize ideas.' },
    chatPlaceholder: { de: '{assistant} fragen', en: 'Ask {assistant}' },
    thinking: { de: 'Denke nach...', en: 'Thinking...' },
    searchingDeeper: { de: 'Suche gründlicher...', en: 'Searching deeper...' },
    preparingAnswer: { de: 'Antwort wird vorbereitet …', en: 'Preparing answer …' },
    rewrite: { de: 'Umschreiben', en: 'Rewrite' },
    expand: { de: 'Erweitern', en: 'Expand' },
    spell: { de: 'Rechtschreibung', en: 'Spelling' },
    enhanceLabel: { de: 'Verbessern', en: 'Improve' },
    enhanceTooltip: { de: 'Entwurf mit KI verbessern', en: 'Improve draft with AI' },
    attachFiles: { de: 'Fotos oder Dateien hinzufügen', en: 'Add photos or files' },
    capabilities: { de: 'Fähigkeiten', en: 'Capabilities' },
    webSearchTool: { de: 'Websuche', en: 'Web search' },
    webSearchToolOff: { de: 'Websuche deaktivieren', en: 'Turn web search off' },
    webSearchToolActive: { de: 'Websuche aktiv — zum Deaktivieren klicken', en: 'Web search on — click to turn off' },
    enhanceNeedsDraft: { de: 'Tippe zuerst einen Entwurf, um ihn zu verbessern.', en: 'Type a draft first to improve it.' },
    activeSources: { de: 'Aktive Quellen', en: 'Active sources' },
    reasoningMode: { de: 'Gedankengang-Modus', en: 'Reasoning Mode' },
    reasoningLabel: { de: 'Gedankengang', en: 'Chain of Thought' },
    reasoningToggle: { de: 'Gedankengang-Modus umschalten', en: 'Toggle reasoning mode' },
    reasoningLevelLabel: { de: 'Level des Gedankengangs', en: 'Reasoning level' },
    low: { de: 'Niedrig', en: 'Low' },
    medium: { de: 'Mittel', en: 'Medium' },
    high: { de: 'Hoch', en: 'High' },
    chatFooter: { de: 'Antworten werden basierend auf deinen hochgeladenen Quellen generiert. Die KI kann Fehler machen, überprüfe wichtige Informationen.', en: 'Answers are generated based on your uploaded sources. The AI can make mistakes, check important information.' },

    // Studio
    flashcards: { de: 'Lernkarten', en: 'Flashcards' },
    slides: { de: 'Folien', en: 'Slides' },
    podcast: { de: 'Podcast', en: 'Podcast' },
    podcastEnglishOnly: { de: 'Podcast (nur Englisch)', en: 'Podcast (English only)' },
    chart: { de: 'Diagramm', en: 'Chart' },
    abstract: { de: 'Abstract', en: 'Abstract' },
    briefingDoc: { de: 'Briefing', en: 'Briefing Doc' },
    faq: { de: 'FAQ', en: 'FAQ' },
    studyGuide: { de: 'Lernleitfaden', en: 'Study Guide' },
    timeline: { de: 'Zeitleiste', en: 'Timeline' },
    quiz: { de: 'Quiz', en: 'Quiz' },
    mindMap: { de: 'Mindmap', en: 'Mind Map' },
    mindMapAskAbout: { de: 'Im Chat fragen', en: 'Ask in chat' },
    mindMapAskPrompt: { de: 'Erzähl mir mehr über', en: 'Tell me more about' },
    viewGraphForAnswer: { de: 'Graph zu dieser Antwort', en: 'View graph for this answer' },
    viewGraphLabel: { de: 'Wissensgraph', en: 'Knowledge graph' },
    podcastGeneratingScript: { de: 'Generiere Skript...', en: 'Generating script...' },
    podcastGeneratingAudio: { de: 'Generiere Audio', en: 'Generating audio' },
    noContent: { de: 'Erstelle Lernmaterialien aus deinen Quellen.', en: 'Create learning materials from your sources.' },
    dataSource: { de: 'Datenquelle (Excel/CSV)', en: 'Data Source (Excel/CSV)' },
    generate: { de: 'Generieren', en: 'Generate' },
    analysis: { de: 'Analyse', en: 'Analysis' },
    // save is already defined in Common
    deleteAnalysis: { de: 'Analyse löschen', en: 'Delete Analysis' },
    saveSuccess: { de: 'Analyse erfolgreich gespeichert', en: 'Analysis saved successfully' },
    saveError: { de: 'Fehler beim Speichern', en: 'Error saving analysis' },
    close: { de: 'Schließen', en: 'Close' },
    toastRegionLabel: { de: 'Benachrichtigungen', en: 'Notifications' },

    // Research
    researchSearching: { de: 'Durchsuche das Web...', en: 'Searching the web...' },
    researchReading: { de: 'Lese Webseiten...', en: 'Reading web pages...' },
    researchSynthesizing: { de: 'Analysiere Inhalte...', en: 'Analyzing content...' },
    researchGenerating: { de: 'Erstelle Bericht...', en: 'Generating report...' },
    researchComplete: { de: 'Recherche abgeschlossen!', en: 'Research complete!' },
    researchCancelled: { de: 'Recherche abgebrochen', en: 'Research cancelled' },
    webResearchFailed: { de: 'Die Webrecherche konnte nicht abgeschlossen werden. Bitte versuche es erneut.', en: 'The web research could not be completed. Please try again.' },
    cancelResearch: { de: 'Abbrechen', en: 'Cancel' },

    // History
    history: { de: 'Verlauf', en: 'History' },
    noHistory: { de: 'Noch kein Verlauf vorhanden.', en: 'No history yet.' },
    chatSwitchedAnnouncement: { de: 'Chat geöffnet: {title}', en: 'Chat opened: {title}' },
    chatSwitchFirst: { de: 'Kein Chat weiter oben im Verlauf', en: 'No chat further up in the history' },
    chatSwitchLast: { de: 'Kein Chat weiter unten im Verlauf', en: 'No chat further down in the history' },
    // Pinned chats: their own section at the top of the history.
    pinnedChats: { de: 'Angepinnt', en: 'Pinned' },
    pinChat: { de: 'Anpinnen', en: 'Pin' },
    unpinChat: { de: 'Lösen', en: 'Unpin' },
    // The user's own sections of the history.
    sectionCreate: { de: 'Neuen Abschnitt erstellen', en: 'Create new section' },
    sectionNew: { de: 'Neuer Abschnitt', en: 'New section' },
    sectionRename: { de: 'Abschnitt umbenennen', en: 'Rename section' },
    sectionDelete: { de: 'Abschnitt löschen', en: 'Delete section' },
    sectionNamePrompt: { de: 'Name des Abschnitts', en: 'Section name' },
    sectionDeleteConfirm: { de: 'Abschnitt „{name}" löschen? Seine Chats bleiben im Verlauf erhalten.', en: 'Delete the section "{name}"? Its chats stay in the history.' },
    sectionCollapseOthers: { de: 'Andere einklappen', en: 'Collapse others' },
    sectionActions: { de: 'Aktionen für Abschnitt', en: 'Section actions' },
    sectionEmpty: { de: 'Hier ist noch nichts', en: 'Nothing here yet' },
    sectionMoveTo: { de: 'Verschieben nach', en: 'Move to' },
    sectionCreateError: { de: 'Der Abschnitt konnte nicht erstellt werden.', en: 'The section could not be created.' },
    sectionRenameError: { de: 'Der Abschnitt konnte nicht umbenannt werden.', en: 'The section could not be renamed.' },
    sectionDeleteError: { de: 'Der Abschnitt konnte nicht gelöscht werden.', en: 'The section could not be deleted.' },
    sectionRemoveFrom: { de: 'Aus Abschnitt entfernen', en: 'Remove from section' },
    sectionMoveUp: { de: 'Nach oben verschieben', en: 'Move up' },
    sectionMoveDown: { de: 'Nach unten verschieben', en: 'Move down' },
    movePinUp: { de: 'Nach oben', en: 'Move up' },
    movePinDown: { de: 'Nach unten', en: 'Move down' },
    pinOrderError: { de: 'Die Reihenfolge konnte nicht gespeichert werden.', en: 'The order could not be saved.' },
    pinChatError: { de: 'Der Chat konnte nicht angepinnt werden.', en: 'The chat could not be pinned.' },
    unpinChatError: { de: 'Der Chat konnte nicht gelöst werden.', en: 'The chat could not be unpinned.' },
    // The history's filter menu (sidebar, beside the „Verlauf" heading).
    historyFilter: { de: 'Verlauf filtern', en: 'Filter history' },
    historyFilterActive: { de: 'Verlauf filtern (Filter aktiv)', en: 'Filter history (filter active)' },
    historyFilterTopic: { de: 'Thema', en: 'Topic' },
    historyFilterTopicOpen: { de: 'Geöffnetes Thema', en: 'Open topic' },
    historyFilterSection: { de: 'Bereich', en: 'Section' },
    historyFilterActivity: { de: 'Letzte Aktivität', en: 'Last activity' },
    historyFilterAll: { de: 'Alle', en: 'All' },
    historyFilterWeek: { de: 'Letzte 7 Tage', en: 'Last 7 days' },
    historyFilterMonth: { de: 'Letzte 30 Tage', en: 'Last 30 days' },
    historyGroupBy: { de: 'Gruppieren nach', en: 'Group by' },
    historyGroupDay: { de: 'Tag', en: 'Day' },
    historyGroupNone: { de: 'Keine', en: 'None' },
    historySortBy: { de: 'Sortieren nach', en: 'Sort by' },
    historySortCreated: { de: 'Erstellt', en: 'Created' },
    historyFilterReset: { de: 'Filter zurücksetzen', en: 'Reset filters' },
    historyLoading: { de: 'Chats werden geladen', en: 'Loading chats' },
    historyLoadMore: { de: 'Weitere Chats laden', en: 'Load more chats' },
    historyLoadMoreError: { de: 'Weitere Chats konnten nicht geladen werden.', en: 'Could not load more chats.' },
    historyLoadError: { de: 'Der Verlauf konnte nicht geladen werden.', en: 'Could not load chat history.' },
    historyRetry: { de: 'Erneut laden', en: 'Try again' },
    historyFilterEmpty: { de: 'Kein Chat passt zum Filter.', en: 'No chat matches the filter.' },
    chat: { de: 'Chat', en: 'Chat' },
    historyKindResearch: { de: 'Bericht', en: 'Report' },

    // Prompts & Alerts
    confirmDeleteChat: { de: 'Bist du sicher, dass du diesen Chat-Verlauf löschen möchtest?', en: 'Are you sure you want to delete this chat history?' },
    confirmDeleteKB: { de: 'Bist du sicher, dass du dieses Thema löschen möchtest?', en: 'Are you sure you want to delete this topic?' },
    // Zwei Varianten derselben Frage: die Chat-Warnung erscheint nur, wenn es
    // wirklich Chats zu verlieren gibt (chatCount > 0 in useKbRemoval) — sonst
    // stuende dort "0 deiner Chats werden geloescht".
    confirmLeaveKb: { de: 'Dieses Thema verlassen? {count} deiner Chats darin werden dabei gelöscht.', en: 'Leave this topic? {count} of your chats in it will be deleted.' },
    confirmLeaveKbNoChats: { de: 'Dieses Thema verlassen?', en: 'Leave this topic?' },
    // Subscriber (no kb_members row) removing a public KB tile: unlike
    // leaving a membership, this deletes no chats — access survives via rule
    // 4 of EffectiveRole — so the wording must not carry a chat warning.
    confirmUnsubscribeKb: { de: 'Dieses Thema nicht mehr abonnieren?', en: 'Unsubscribe from this topic?' },
    // Ein globales Thema abbestellen („Abbestellen…" im Kartenmenü von
    // „Geteiltes Wissen"): keine Mitgliedschaft wird aufgeloest, keine Chats
    // werden geloescht, das Thema bleibt unter „Entdecken" auffindbar. Genau
    // das muss der Text sagen (siehe useKbRemoval).
    confirmUnsubscribeTopic: {
        de: 'Dieses Thema abbestellen? Deine Chats bleiben erhalten, und du findest es jederzeit unter „Entdecken" wieder.',
        en: 'Unsubscribe from this topic? Your chats are kept, and you can find it again any time under "Discover".',
    },
    confirmDeleteFile: { de: 'Bist du sicher, dass du diese Quelle löschen möchtest? Dies entfernt auch alle daraus extrahierten Informationen.', en: 'Are you sure you want to delete this source? This will also remove all extracted information.' },
    enterKBName: { de: 'Name für dein Thema eingeben:', en: 'Enter a name for your topic:' },
    bulkInvite: { de: 'Sammeleinladung', en: 'Bulk invite' },
    singleShare: { de: 'Einzeln', en: 'Single' },
    bulkInvitePaste: { de: 'Benutzernamen einfügen, getrennt durch Komma, Leerzeichen oder Zeilenumbruch (max. 500).', en: 'Paste usernames, separated by comma, space, or newline (max 500).' },
    bulkInviteButton: { de: 'Alle einladen', en: 'Invite all' },
    pendingInvites: { de: 'Ausstehende Einladungen', en: 'Pending invites' },
    pendingInviteHint: { de: 'Noch nicht angemeldet – Zugriff erfolgt bei erster Anmeldung.', en: 'Not logged in yet — they get access on first sign-in.' },
    noAccountYet: { de: 'Noch kein Konto für "{username}"', en: 'No account yet for "{username}"' },
    inviteAnyway: { de: 'Trotzdem einladen', en: 'Invite anyway' },
    inviteAnywaySuccess: { de: 'Einladung ausstehend für "{username}"', en: 'Invite pending for "{username}"' },
    bulkInviteSummary: { de: '{shared} sofort geteilt · {pending} ausstehend · {already} bereits berechtigt', en: '{shared} shared now · {pending} pending · {already} already had access' },
    bulkInviteError: { de: 'Sammeleinladung fehlgeschlagen', en: 'Bulk invite failed' },
    revokeInvite: { de: 'Einladung zurückziehen', en: 'Revoke invite' },
    inviteLinks: { de: 'Einladungslinks', en: 'Invite links' },
    inviteLinkLabel: { de: 'Bezeichnung (optional)', en: 'Label (optional)' },
    inviteLinkLabelPlaceholder: { de: 'z. B. Kurs oder Gruppe', en: 'e.g. course or group' },
    createInviteLink: { de: 'Link erstellen', en: 'Create link' },
    inviteLinkCreated: { de: 'Einladungslink erstellt', en: 'Invite link created' },
    inviteLinkCopied: { de: 'Link kopiert', en: 'Link copied' },
    inviteLinkCreateError: { de: 'Link konnte nicht erstellt werden', en: 'Could not create link' },
    inviteLinkRevokeError: { de: 'Link konnte nicht widerrufen werden', en: 'Could not revoke link' },
    inviteLinkFetchError: { de: 'Einladungslinks konnten nicht geladen werden', en: 'Could not load invite links' },
    revokeInviteLinkTitle: { de: 'Einladungslink widerrufen?', en: 'Revoke invite link?' },
    revokeInviteLinkMessage: { de: 'Niemand kann ihm mehr beitreten. Wer ihn bereits genutzt hat, behält seinen Zugriff.', en: 'Nobody can join with it any more. People who already used it keep their access.' },
    revokeInviteLink: { de: 'Widerrufen', en: 'Revoke' },
    inviteLinkUses: { de: 'Nutzungen', en: 'Uses' },
    inviteLinkNeverUsed: { de: 'Noch nicht genutzt', en: 'Not used yet' },
    inviteLinkLastUsed: { de: 'Zuletzt genutzt', en: 'Last used' },
    inviteLinkUnnamed: { de: 'Ohne Bezeichnung', en: 'Unnamed' },
    noInviteLinks: { de: 'Noch keine Einladungslinks', en: 'No invite links yet' },
    selectPermission: { de: 'Berechtigung auswählen', en: 'Select permission' },
    viewPermission: { de: 'Lesen', en: 'View' },
    editPermission: { de: 'Bearbeiten', en: 'Edit' },
    // The third assignable role. Ownership is not assignable here — it moves
    // only through the explicit transfer action (kbaccess.Assignable).
    adminPermission: { de: 'Verwalten', en: 'Administer' },
    kbTuning: { de: 'RAG-Einstellungen', en: 'RAG settings' },
    enterRecipientUsername: { de: 'Empfänger-Benutzername eingeben', en: 'Enter recipient username' },
    confirmShare: { de: 'Teilen bestätigen', en: 'Confirm share' },
    // Members dialog (Task 9 of the four-role KB permission model) — replaces
    // the two-value ShareModal with a four-role member list + ownership
    // transfer. kbRoleView/Edit/Admin/Owner above name the roles themselves;
    // these name the dialog's actions.
    members: { de: 'Mitglieder', en: 'Members' },
    memberActions: { de: 'Aktionen für {username}', en: 'Actions for {username}' },
    allMembers: { de: 'Alle Mitglieder', en: 'All members' },
    addMembers: { de: 'Mitglieder hinzufügen', en: 'Add members' },
    byUsername: { de: 'Per Benutzername', en: 'By username' },
    usernamesLabel: { de: 'Benutzernamen', en: 'Usernames' },
    usernamesHint: { de: 'Mehrere Namen per Komma oder Zeilenumbruch einfügen.', en: 'Separate several names with commas or line breaks.' },
    uploadCsv: { de: 'CSV hochladen', en: 'Upload CSV' },
    roleLabel: { de: 'Rolle', en: 'Role' },
    addOnePerson: { de: '1 Person hinzufügen', en: 'Add 1 person' },
    addNPeople: { de: '{count} Personen hinzufügen', en: 'Add {count} people' },
    newInviteLink: { de: 'Neuer Link', en: 'New link' },
    inviteLinkTitle: { de: 'Titel', en: 'Title' },
    inviteLinkRoleHint: { de: 'Wer über den Link beitritt, erhält die gewählte Rolle.', en: 'Whoever joins through the link gets the chosen role.' },
    activeInviteLinks: { de: 'Aktive Links', en: 'Active links' },
    inviteLinkUsedTimes: { de: 'Von {count} Personen genutzt', en: 'Used by {count} people' },
    inviteLinkUsedOnce: { de: 'Von 1 Person genutzt', en: 'Used by 1 person' },
    inviteLinkActions: { de: 'Aktionen für {label}', en: 'Actions for {label}' },
    done: { de: 'Fertig', en: 'Done' },
    breadcrumbNav: { de: 'Navigationspfad', en: 'Breadcrumb' },
    backTo: { de: 'Zurück zu', en: 'Back to' },
    alreadyMember: { de: 'Bereits Mitglied', en: 'Already a member' },
    selectedPeople: { de: 'Ausgewählte Personen', en: 'Selected people' },
    tabToAdd: { de: 'Tab zum Hinzufügen', en: 'Tab to add' },
    removeChip: { de: '{label} entfernen', en: 'Remove {label}' },
    chipResolving: { de: 'wird geprüft', en: 'checking' },
    chipPending: { de: 'noch kein Konto, wird bei der ersten Anmeldung hinzugefügt', en: 'no account yet, added on first sign-in' },
    chipInvalid: { de: 'kein gültiger Benutzername', en: 'not a valid username' },
    chipLookupFailed: { de: 'konnte nicht geprüft werden', en: 'could not be checked' },
    pendingChipsNotice: { de: '{names} hat noch kein Konto und wird bei der ersten Anmeldung hinzugefügt.', en: '{names} has no account yet and will be added on first sign-in.' },
    skippedChipsNotice: { de: 'Wird nicht hinzugefügt: {names}', en: 'Not added: {names}' },
    removeShare: { de: 'Aus Thema entfernen', en: 'Remove from topic' },
    removeMemberTitle: { de: 'Mitglied entfernen?', en: 'Remove member?' },
    removeMemberMessage: { de: '„{username}“ verliert den Zugriff auf dieses Thema.', en: '"{username}" loses access to this topic.' },
    removeMemberConfirm: { de: 'Entfernen', en: 'Remove' },
    selectRole: { de: 'Rolle auswählen', en: 'Select role' },
    makeOwner: { de: 'Zum Besitzer machen', en: 'Make owner' },
    makeOwnerTitle: { de: 'Besitz übertragen?', en: 'Transfer ownership?' },
    makeOwnerMessage: { de: '„{username}“ wird neuer Besitzer dieses Themas, du wirst dabei zum Admin.', en: '"{username}" becomes the owner of this topic, and you become an admin.' },
    makeOwnerConfirm: { de: 'Übertragen', en: 'Transfer' },
    ownerLabel: { de: 'Owner – Rolle kann nicht geändert werden', en: 'Owner — role cannot be changed' },

    // Upload Modal
    dropFilesHere: { de: 'Dateien hier ablegen', en: 'Drop files here' },
    insertText: { de: 'Text einfügen', en: 'Insert Text' },
    textTitle: { de: 'Titel', en: 'Title' },
    textContent: { de: 'Inhalt', en: 'Content' },
    textTitleRequired: { de: 'Titel ist erforderlich', en: 'Title is required' },
    textContentRequired: { de: 'Inhalt ist erforderlich', en: 'Content is required' },
    addTextSource: { de: 'Text hinzufügen', en: 'Add Text' },
    backToUpload: { de: 'Zurück zum Hochladen', en: 'Back to Upload' },

    // Home sections (accordions). `globalKBs` is kept for the admin surfaces
    // that still speak of "global KBs"; the overview calls the same set
    // "Favoriten", because that is what it now shows — the public KBs the
    // user chose to keep, not every public KB that exists.
    homeFavorites: { de: 'Favoriten', en: 'Favorites' },
    homeSharedWithMe: { de: 'Mit mir geteilt', en: 'Shared with me' },

    // Global Knowledge Bases
    globalBadge: { de: 'Global', en: 'Global' },
    confirmDeleteGlobalKb: { de: 'Dieses globale Thema wirklich löschen? Alle Quellen und Chats werden gelöscht.', en: 'Delete this global topic? All sources and chats will be deleted.' },
    removeFromMyView: { de: 'Aus meiner Ansicht entfernen', en: 'Remove from my view' },
    removeFromFavorites: { de: 'Aus Favoriten entfernen', en: 'Remove from favorites' },
    editSettings: { de: 'Einstellungen bearbeiten', en: 'Edit settings' },
    openKb: { de: 'Thema öffnen', en: 'Open topic' },
    // Entry point for KbSettingsPanel (RAG-Einstellungen / Evals / Workflow).
    kbAdvancedSettings: { de: 'RAG-Settings', en: 'RAG settings' },
    // KB rename (owner of a private KB / system admin on a public KB).
    renameKb: { de: 'Thema umbenennen', en: 'Rename topic' },
    rename: { de: 'Umbenennen', en: 'Rename' },
    renameKbPrompt: { de: 'Neuer Name für das Thema:', en: 'New name for the topic:' },
    kbRenameError: { de: 'Fehler beim Umbenennen des Themas', en: 'Error renaming topic' },
    kbNameTooLong: { de: 'Der Name darf höchstens 255 Zeichen lang sein', en: 'The name must not exceed 255 characters' },

    // KB Catalog Modal
    /* The header's global search (card KI-837). The placeholder doubles as the
     * field's accessible name, as the catalog field's did — one string, so the
     * two cannot drift. Group headings use the KI-799 vocabulary (Themen,
     * Quellen, Chats), not „Knowledge Bases". `{query}` is replaced with the
     * trimmed search text. */
    globalSearchPlaceholder: { de: 'Themen, Quellen und Chats durchsuchen…', en: 'Search topics, sources and chats…' },
    kbdCtrl: { de: 'Strg', en: 'Ctrl' },
    /* The sidebar row that opens the search palette, and the palette's name. */
    searchOpen: { de: 'Suchen', en: 'Search' },
    searchPaletteTitle: { de: 'Suche', en: 'Search' },
    searchFooterAllTopics: { de: 'Alle Themen', en: 'All topics' },
    searchFooterOpen: { de: 'Öffnen', en: 'Open' },
    searchFooterNavigate: { de: 'Navigieren', en: 'Navigate' },
    searchFooterClose: { de: 'Schließen', en: 'Close' },
    searchDefaultsNavigation: { de: 'Navigation', en: 'Navigation' },
    searchDefaultsAccount: { de: 'Konto', en: 'Account' },
    searchDefaultsChat: { de: 'Chat', en: 'Chat' },
    searchDefaultsRecentChats: { de: 'Letzte Unterhaltungen', en: 'Recent conversations' },
    globalSearchResults: { de: 'Suchergebnisse', en: 'Search results' },
    globalSearchGroupTopics: { de: 'Themen', en: 'Topics' },
    globalSearchGroupSources: { de: 'Quellen', en: 'Sources' },
    globalSearchGroupChats: { de: 'Chats', en: 'Chats' },
    globalSearchGroupMessages: { de: 'Nachrichten', en: 'Messages' },
    globalSearchLoading: { de: 'Suche läuft …', en: 'Searching …' },
    globalSearchNoResults: { de: 'Keine Treffer für „{query}“', en: 'No results for “{query}”' },
    globalSearchRateLimited: { de: 'Zu viele Suchanfragen – bitte einen Moment warten.', en: 'Too many searches – please wait a moment.' },
    globalSearchError: { de: 'Die Suche ist gerade nicht verfügbar.', en: 'Search is unavailable right now.' },
    /* The topic header's scoped search. `{topic}` is the
     * topic's name — the placeholder doubles as the accessible name, so the
     * scope is audible, not only visible. */
    topicSearchPlaceholder: { de: 'In „{topic}“ suchen…', en: 'Search in “{topic}”…' },
    topicSearchAllTopics: { de: 'In allen Themen suchen', en: 'Search all topics' },
    topicSearchNoResults: { de: 'Keine Treffer für „{query}“ in diesem Thema', en: 'No results for “{query}” in this topic' },
    topicSearchTopicUnavailable: { de: 'Dieses Thema ist nicht mehr verfügbar. Du kannst in allen Themen suchen.', en: 'This topic is no longer available. You can search all topics instead.' },
    globalSearchShowAllInDiscover: { de: 'Alle passenden Themen in „Entdecken“ anzeigen', en: 'Show all matching topics in Discover' },
    /* The catalog's empty state. Two keys, because it renders as a heading and
     * a line under it — a `\n` in one string cannot carry that. It replaces the
     * flat „Keine öffentlichen Wissensdatenbanken gefunden.", which reported a
     * failed lookup; this says the shelf is empty and will fill, which is the
     * true statement on a page whose content other people supply. */
    catalogEmptyTitle: { de: 'Keine weiteren Themen verfügbar', en: 'No further topics available' },
    catalogEmptyBody: {
      de: 'Sobald neue Themen für alle Mitglieder der JLU bereitgestellt werden, findest du sie hier.',
      en: 'As soon as new topics are made available to all JLU members, you will find them here.',
    },
    // Der Katalog zeigt zunaechst nur die erste Seite; {n} ist die Zahl der
    // noch verborgenen KBs (t() kann nicht interpolieren, daher .replace).
    catalogShowMore: { de: 'Alle {n} weiteren anzeigen', en: 'Show {n} more' },
    catalogShowLess: { de: 'Weniger anzeigen', en: 'Show less' },
    // `subscribe` already exists (RSS-feed subscribe button) with the identical
    // Abonnieren/Subscribe copy — reused here rather than duplicating the key.
    unsubscribe: { de: 'Abbestellen', en: 'Unsubscribe' },
    subscribedBadge: { de: 'Abonniert', en: 'Subscribed' },
    subscriptionError: { de: 'Abo konnte nicht geändert werden.', en: 'Could not change the subscription.' },
    kbName: { de: 'Name', en: 'Name' },
    kbSettingsTitle: { de: 'Thema-Einstellungen', en: 'Topic settings' },
    // RAG settings panel (components/kbSettings/KbSettingsPanel.tsx; system admins).
    ragTabSettings: { de: 'RAG-Einstellungen', en: 'RAG settings' },
    ragTabEvals: { de: 'Evals', en: 'Evals' },
    ragTabWorkflow: { de: 'Workflow', en: 'Workflow' },
    ragForbiddenTitle: { de: 'Keine Berechtigung', en: 'No permission' },
    ragForbiddenBody: { de: 'Die RAG-Einstellungen sind Systemadmins vorbehalten, und das nur bei eigenen, geteilten oder öffentlichen Themen: Ein fremdes Thema, das niemand mit anderen teilt, bleibt privat.', en: 'RAG settings are reserved for system admins, and only for their own, shared or public topics: someone else\'s topic that nobody shares stays private.' },
    ragLoading: { de: 'Wird geladen…', en: 'Loading…' },
    ragLoadError: { de: 'Die RAG-Einstellungen konnten nicht geladen werden.', en: 'Could not load the RAG settings.' },
    ragSaveError: { de: 'Die RAG-Einstellungen konnten nicht gespeichert werden.', en: 'Could not save the RAG settings.' },
    ragResetError: { de: 'Die Einstellung konnte nicht zurückgesetzt werden.', en: 'Could not reset the setting.' },
    ragSearchPlaceholder: { de: 'Einstellungen durchsuchen…', en: 'Search settings…' },
    ragSearchLabel: { de: 'Einstellungen durchsuchen', en: 'Search settings' },
    ragExpandAll: { de: 'Alle aufklappen', en: 'Expand all' },
    ragCollapseAll: { de: 'Alle zuklappen', en: 'Collapse all' },
    ragOverriddenTitle: { de: 'Für dieses Thema überschrieben', en: 'Overridden for this topic' },
    ragOverriddenBadge: { de: 'überschrieben', en: 'overridden' },
    ragReingestBadgeTitle: { de: 'Wirkt erst nach dem Neueinlesen', en: 'Takes effect after re-ingest' },
    ragReingestBadge: { de: 'Neueinlesen', en: 're-ingest' },
    ragResetTitle: { de: 'Auf den globalen Standard zurücksetzen', en: 'Reset to global default' },
    ragReset: { de: 'Zurücksetzen', en: 'Reset' },
    ragReingestConfirm: { de: 'Diese Änderungen ({labels}) wirken erst, wenn alle Quellen dieses Themas neu eingelesen sind. Jetzt neu einlesen?', en: 'These changes ({labels}) only take effect after re-ingesting all sources in this topic. Schedule the re-ingest now?' },
    ragReingestRequiredTitle: { de: 'Neueinlesen nötig', en: 'Re-ingest required' },
    ragReingestQueued: { de: '{count} Quellen zum Neueinlesen eingeplant.', en: 'Queued {count} sources for re-ingest.' },
    ragReingestNone: { de: 'In diesem Thema gibt es keine Quellen zum Neueinlesen.', en: 'No sources to re-ingest in this topic.' },
    ragReingestScheduledTitle: { de: 'Neueinlesen eingeplant', en: 'Re-ingest scheduled' },
    ragModelNameLabel: { de: 'API-Modellname', en: 'API model name' },
    ragModelNameCopyTitle: { de: 'Modellnamen für die OpenAI-kompatible API kopieren', en: 'Copy the model name for the OpenAI-compatible API' },
    ragModelNameCopyLabel: { de: 'API-Modellnamen kopieren', en: 'Copy API model name' },
    ragModelNameCopied: { de: 'Kopiert', en: 'Copied' },
    /* The gear in the topic view's bar, and its marker for settings that
     * differ from the template. */
    topicSettingsButton: { de: 'Einstellungen des Themas', en: 'Topic settings' },
    topicSettingsCustomized: { de: 'angepasst', en: 'customised' },
    topicDiffOwnRole: { de: 'Eigene Rolle', en: 'Own role' },
    topicDiffOwnRules: { de: 'Eigene Regeln', en: 'Own rules' },
    topicDiffOwnStartPage: { de: 'Eigene Startseite', en: 'Own start page' },
    kbSettingsTabBehavior: { de: 'Verhalten', en: 'Behaviour' },
    kbSettingsTabRoles: { de: 'Berechtigungen', en: 'Permissions' },
    rrSubtitle: { de: 'Legt fest, was Bearbeiter und Leser in diesem Thema dürfen.', en: 'Defines what editors and viewers may do in this topic.' },
    rrAssignPeople: { de: 'Personen zuweisen', en: 'Assign people' },
    rrColRight: { de: 'Recht', en: 'Right' },
    rrRoleSwitcher: { de: 'Rolle', en: 'Role' },
    rrRoleOwnerTipLead: { de: 'Hat das Thema erstellt oder übernommen.', en: 'Created or took over the topic.' },
    rrRoleAdminTipLead: { de: 'Verwaltet das Thema gemeinsam mit dem Besitzer.', en: 'Manages the topic together with the owner.' },
    rrRoleEditTipLead: { de: 'Pflegt die Quellen des Themas: lädt hoch, ersetzt und entfernt Dokumente.', en: 'Maintains the topic’s sources: uploads, replaces and removes documents.' },
    rrRoleViewTipLead: { de: 'Nutzt das Thema: stellt Fragen und liest die Antworten.', en: 'Uses the topic: asks questions and reads the answers.' },
    rrTipAlwaysAll: { de: 'Hat immer alle Rechte', en: 'Always has every right' },
    rrTipOwnerInvite: { de: 'Lädt Personen in jeder Rolle ein', en: 'Invites people in any role' },
    rrTipOwnerGrant: { de: 'Vergibt jede Rolle', en: 'Grants any role' },
    rrTipAdminInvite: { de: 'Lädt Personen bis zur Rolle Admin ein', en: 'Invites people up to the admin role' },
    rrTipAdminGrant: { de: 'Vergibt Rollen bis Admin', en: 'Grants roles up to admin' },
    rrTipConfigurable: { de: 'Rechte in dieser Tabelle einstellbar', en: 'Rights set in this table' },
    rrTipNeverEdit: { de: 'Kann Quellen nie bearbeiten', en: 'Can never edit sources' },
    rrTipNoRoles: { de: 'Kann keine Rollen vergeben', en: 'Cannot grant roles' },
    rrRoleInfo: { de: 'Was die Rolle darf', en: 'What this role may do' },
    rrTipNotChangeable: { de: 'Nicht änderbar', en: 'Cannot be changed' },
    rrRoleEditDesc: { de: 'Bearbeiter pflegen die Quellen dieses Themas.', en: 'Editors maintain the sources of this topic.' },
    rrRoleViewDesc: { de: 'Leser stellen Fragen an das Thema und lesen die Antworten.', en: 'Viewers ask the topic questions and read the answers.' },
    rrGroupTopic: { de: 'Thema', en: 'Topic' },
    rrGroupSidebar: { de: 'Quellen in der Sidebar', en: 'Sources in the sidebar' },
    rrGroupAnswers: { de: 'Antworten', en: 'Answers' },
    rrRightInvite: { de: 'Personen einladen', en: 'Invite people' },
    rrRightInviteHint: { de: 'Personen per Benutzername oder Einladungslink ins Thema holen', en: 'Add people by username or invite link' },
    rrRightSeeSources: { de: 'Sehen', en: 'See' },
    rrRightSeeSourcesHint: { de: 'Die Quellenliste in der Seitenleiste', en: 'The source list in the sidebar' },
    rrRightAddSources: { de: 'Hinzufügen', en: 'Add' },
    rrRightAddSourcesHint: { de: 'Quellen hochladen oder hinzufügen (Datei, Text, Web, RSS, Confluence, Git)', en: 'Upload or add sources (file, text, web, RSS, Confluence, Git)' },
    rrRightPreviewSources: { de: 'Vorschau öffnen', en: 'Open preview' },
    rrRightPreviewSourcesHint: { de: 'Quellen in der App ansehen (PDF, Bilder, Dokumente, Tabellen), ohne Download. Kein Schutz für vertrauliche Inhalte.', en: 'View sources in the app (PDF, images, documents, tables) without a download. No protection for confidential content.' },
    rrRightDownloadSources: { de: 'Originale herunterladen', en: 'Download originals' },
    rrRightDownloadSourcesHint: { de: 'Originaldateien herunterladen. Enthält „Vorschau öffnen“.', en: 'Download the original files. Includes "Open preview".' },
    rrImpliedByDownload: { de: 'In „Originale herunterladen“ enthalten.', en: 'Included in "Download originals".' },
    rrPreviewOnlyTitle: { de: 'Vorschau ohne Download ist kein Schutz', en: 'A preview without download is no protection' },
    rrPreviewOnlyWarning: { de: '{roles} können Quellen in der Vorschau öffnen, aber nicht herunterladen. Die Vorschau lädt die Datei trotzdem in den Browser: Wer sich mit Entwicklerwerkzeugen auskennt, kann sie dort speichern. Für vertrauliche Quellen „Vorschau öffnen“ ausschalten.', en: '{roles} can open sources in the preview but not download them. The preview still loads the file into the browser, where anyone familiar with developer tools can save it. Turn off "Open preview" for confidential sources.' },
    rrRolesAnd: { de: ' und ', en: ' and ' },
    rrRolePluralEdit: { de: 'Bearbeiter', en: 'Editors' },
    rrRolePluralView: { de: 'Leser', en: 'Viewers' },
    rrRightEditSources: { de: 'Bearbeiten', en: 'Edit' },
    rrRightEditSourcesHint: { de: 'Quellen ändern, synchronisieren, löschen und erneut verarbeiten', en: 'Change, sync, delete and reprocess sources' },
    rrRightSeeCitations: { de: 'Quellenangaben anzeigen', en: 'Show citations' },
    rrRightSeeCitationsHint: { de: 'Quellenangaben unter den Antworten', en: 'Citations below the answers' },
    rrScopeAllRoles: { de: 'alle Rollen', en: 'all roles' },
    rrScopeUpToAdmin: { de: 'bis Admin', en: 'up to admin' },
    rrGranted: { de: 'ja', en: 'yes' },
    rrDenied: { de: 'nein', en: 'no' },
    rrNo: { de: 'Nein', en: 'No' },
    rrNotApplicable: { de: 'nicht vorgesehen', en: 'not applicable' },
    rrFixedCell: { de: 'fest durch die Rolle', en: 'fixed by the role' },
    rrRequiresSee: { de: 'Setzt „Sehen“ voraus.', en: 'Requires "See".' },
    rrAlwaysAll: { de: '{owner} und {admin} haben immer alle Rechte. Besitzer vergeben jede Rolle, Admins alle Rollen unterhalb von Admin.', en: '{owner} and {admin} always have every right. Owners grant any role, admins every role below admin.' },
    kbSettingsNoChanges: { de: 'Keine Änderungen', en: 'No changes' },
    kbSettingsSaved: { de: 'Gespeichert', en: 'Saved' },
    kbSettingsKeywordsBehavior: { de: 'Persona Ton Anweisungen Prompt', en: 'persona tone instructions prompt' },
    kbSettingsKeywordsMembers: { de: 'Personen einladen Einladungslink Benutzername Besitzer übertragen entfernen', en: 'people invite link username owner transfer remove' },
    membersIntro: { de: 'Folgende Personen haben Zugriff auf dieses Thema.', en: 'These people have access to this topic.' },
    kbSettingsKeywordsRoles: { de: 'Rollen Rechte Quellen Zitate Download Mitglieder Betrachter Bearbeiter', en: 'roles rights sources citations download members viewer editor' },
    kbSettingsDiscardTitle: { de: 'Änderungen verwerfen?', en: 'Discard changes?' },
    kbSettingsDiscardMessage: { de: 'Deine ungespeicherten Änderungen gehen verloren.', en: 'Your unsaved changes will be lost.' },
    kbSettingsDiscardConfirm: { de: 'Verwerfen', en: 'Discard' },
    ragSystemPromptLabel: { de: 'RAG-Anweisungen (fest)', en: 'RAG instructions (fixed)' },
    ragSystemPromptHint: { de: 'Werden bei jeder Antwort nach deinem System-Prompt angehängt und lassen sich nicht bearbeiten.', en: 'Appended after your system prompt on every answer; not editable.' },
    ragSystemPromptUnavailable: { de: 'Die RAG-Anweisungen konnten nicht geladen werden.', en: 'Could not load the RAG instructions.' },
    uploadFiles: { de: 'Dateien hochladen', en: 'Upload files' },
    noFiles: { de: 'Noch keine Quellen vorhanden.', en: 'No sources yet.' },
    'status.pending': { de: 'Wartend', en: 'Pending' },
    'status.processing': { de: 'Wird verarbeitet', en: 'Processing' },
    'status.completed': { de: 'Fertig', en: 'Completed' },
    'status.error': { de: 'Fehler', en: 'Error' },
    'status.unknown': { de: 'Unbekannt', en: 'Unknown' },
    sharedBy: { de: 'von {name}', en: 'by {name}' },
    unknownUser: { de: 'Unbekannt', en: 'Unknown' },

    // Modal
    inputPlaceholder: { de: 'Eingabe...', en: 'Enter...' },

    // Accessibility - aria-labels
    newChat: { de: 'Neuer Chat', en: 'New Chat' },
    adminSettings: { de: 'Admin-Einstellungen', en: 'Admin settings' },
    closeBanner: { de: 'Banner schließen', en: 'Close banner' },
    closeForm: { de: 'Formular schließen', en: 'Close form' },
    removeModel: { de: 'Modell entfernen', en: 'Remove model' },
    deleteUser: { de: 'Benutzer löschen', en: 'Delete user' },
    back: { de: 'Zurück', en: 'Back' },
    openOriginal: { de: 'Original öffnen', en: 'Open original' },
    editContent: { de: 'Bearbeiten', en: 'Edit' },
    edited: { de: 'Bearbeitet', en: 'Edited' },
    activateConfig: { de: 'Konfiguration aktivieren', en: 'Activate configuration' },
    editConfig: { de: 'Konfiguration bearbeiten', en: 'Edit configuration' },
    deleteConfig: { de: 'Konfiguration löschen', en: 'Delete configuration' },
    editProvider: { de: 'Anbieter bearbeiten', en: 'Edit provider' },
    deleteProvider: { de: 'Anbieter löschen', en: 'Delete provider' },
    vectorDimensions: { de: 'Vektor-Dimensionen', en: 'Vector dimensions' },
    vectorDimensionsHelp: { de: 'Vektor-Dimensionen: leer = automatisch (native Größe des Modells). Ein Wert fordert MRL-gekürzte Vektoren an — nur setzen, wenn das Modell Matryoshka-Kürzung unterstützt; Änderung erfordert Re-Ingest.', en: 'Vector dimensions: empty = auto (model-native size). A value requests MRL-truncated vectors — only set if the model supports Matryoshka truncation; changing it requires a re-ingest.' },
    enterUrl: { de: 'URL eingeben', en: 'Enter URL' },
    bold: { de: 'Fett', en: 'Bold' },
    italic: { de: 'Kursiv', en: 'Italic' },
    heading1: { de: 'Überschrift 1', en: 'Heading 1' },
    heading2: { de: 'Überschrift 2', en: 'Heading 2' },
    list: { de: 'Liste', en: 'List' },
    copyToClipboard: { de: 'In Zwischenablage kopieren', en: 'Copy to clipboard' },
    exportDocx: { de: 'DOCX exportieren', en: 'Export DOCX' },
    filters: { de: 'Filter', en: 'Filters' },
    exportCsv: { de: 'CSV exportieren', en: 'Export CSV' },
    exportPng: { de: 'PNG exportieren', en: 'Export PNG' },
    deleteItem: { de: 'Löschen', en: 'Delete' },
    chatActions: { de: 'Aktionen für', en: 'Actions for' },
    kbActions: { de: 'Aktionen', en: 'Actions' },
    today: { de: 'Heute', en: 'Today' },
    yesterday: { de: 'Gestern', en: 'Yesterday' },
    renameChat: { de: 'Chat umbenennen', en: 'Rename chat' },
    deleteChats: { de: 'Chats löschen', en: 'Delete chats' },
    selectChat: { de: 'Auswählen:', en: 'Select:' },
    selectedCount: { de: '{count} ausgewählt', en: '{count} selected' },
    deleteSelected: { de: 'Ausgewählte löschen', en: 'Delete selected' },
    confirmDeleteChats: { de: '{count} Chats wirklich löschen?', en: 'Delete {count} chats?' },
    renameChatPrompt: { de: 'Neuer Titel für den Chat:', en: 'New title for the chat:' },
    renameChatError: { de: 'Fehler beim Umbenennen des Chats', en: 'Error renaming chat' },

    // Verification badge
    verificationVerified: { de: 'Verifiziert', en: 'Verified' },
    verificationPartial: { de: 'Teilweise verifiziert', en: 'Partially verified' },
    verificationUnverified: { de: 'Nicht verifiziert', en: 'Unverified' },
    verificationLowConfidence: { de: 'Geringe Konfidenz', en: 'Low confidence' },
    verificationScoreLabel: { de: 'Konfidenz', en: 'Confidence' },
    verificationIssuesLabel: { de: 'Anmerkungen', en: 'Notes' },

    // Conflicting-sources badge (Wave 5 conflict surfacing)
    conflictsBadge: { de: 'Widersprüchliche Quellen', en: 'Conflicting sources' },
    conflictKindContradiction: { de: 'Widerspruch', en: 'Contradiction' },
    conflictKindSuperseded: { de: 'überholt', en: 'superseded' },
    conflictNewerPrefix: { de: 'neuer', en: 'newer' },

    // Sources
    sourcesLabel: { de: 'Quellen:', en: 'Sources:' },
    sourceCount: { de: 'Quelle', en: 'Source' },
    openInDocument: { de: 'Im Dokument öffnen', en: 'Open in document' },
    sourceDateLabel: { de: 'Datum:', en: 'Date:' },
    answerSourcesToggle: { de: 'Quellen', en: 'Sources' },
    hitsLabel: { de: 'Treffer', en: 'hits' },
    citationChipLabel: { de: 'Quelle {n}: {title}', en: 'Source {n}: {title}' },
    sourceNumberLabel: { de: 'Quelle {n}', en: 'Source {n}' },
    pageAbbrev: { de: 'S.', en: 'p.' },
    sourceKindPdf: { de: 'PDF', en: 'PDF' },
    sourceKindTable: { de: 'Tabelle', en: 'Spreadsheet' },
    sourceKindMarkdown: { de: 'Markdown', en: 'Markdown' },
    sourceKindText: { de: 'Text', en: 'Text' },
    sourceKindWord: { de: 'Textdokument', en: 'Text document' },
    sourceKindSlides: { de: 'Präsentation', en: 'Presentation' },
    sourceKindImage: { de: 'Bild', en: 'Image' },
    sourceKindAudio: { de: 'Audio', en: 'Audio' },
    sourceKindVideo: { de: 'Video', en: 'Video' },
    sourceKindDocument: { de: 'Dokument', en: 'Document' },
    sourcesShowAll: { de: 'Alle {count} Quellen', en: 'All {count} sources' },
    sourcesShowList: { de: 'Zur Quellenliste', en: 'Source list' },
    openInSource: { de: 'In Quelle öffnen', en: 'Open in source' },
    citationSuspectNoOverlap: { de: 'Nicht bestätigt: Diese Quelle enthält keine erkennbaren Wörter der zitierten Aussage. Prüfe die Stelle selbst.', en: 'Not confirmed: this source shares no recognisable words with the cited statement. Check the passage yourself.' },
    citationSuspectOutOfRange: { de: 'Nicht bestätigt: Das Zitat verweist auf eine Quelle, die zu dieser Antwort nicht gefunden wurde.', en: 'Not confirmed: the citation points to a source that was not retrieved for this answer.' },
    sourcePassagesCited: { de: '{count} Stellen zitiert', en: '{count} passages cited' },
    noMatchingSources: { de: 'Keine passenden Quellen gefunden', en: 'No matching sources found' },
    sourcePanelLabel: { de: 'Quelle', en: 'Source' },
    sidePanelLabel: { de: 'Seitenbereich', en: 'Side panel' },
    sidePanelShow: { de: 'Seitenbereich einblenden', en: 'Show side panel' },
    sidePanelHide: { de: 'Seitenbereich ausblenden', en: 'Hide side panel' },
    sidePanelTabs: { de: 'Geöffnete Inhalte', en: 'Open items' },
    sidePanelResize: { de: 'Breite des Seitenbereichs ändern', en: 'Resize side panel' },
    sidePanelAdd: { de: 'Inhalt öffnen', en: 'Open content' },
    sidePanelMaximize: { de: 'Seitenbereich maximieren', en: 'Maximise side panel' },
    sidePanelRestore: { de: 'Seitenbereich verkleinern', en: 'Restore side panel' },
    sidePanelCitationsKey: { de: 'Q', en: 'C' },
    sidePanelFilesKey: { de: 'D', en: 'F' },
    sidePanelCitations: { de: 'Quellenangaben', en: 'Citations' },
    sidePanelCloseCitations: { de: 'Quellenangaben schließen', en: 'Close citations' },
    sidePanelCitationsQuestion: { de: 'Frage', en: 'Question' },
    sidePanelCitationsEmpty: { de: 'Noch keine Quellenangaben in diesem Chat.', en: 'No citations in this chat yet.' },
    sidePanelCitationsEmptyHint: { de: 'Sobald eine Antwort Quellen zitiert, stehen sie hier.', en: 'Once an answer cites sources, they are listed here.' },
    sourcePanelReadOnly: { de: 'schreibgeschützte Vorschau', en: 'read-only preview' },
    sourcePanelPassages: { de: '{count} Stellen in der Antwort zitiert', en: '{count} passages cited in the answer' },
    sourcePanelPassagesOne: { de: '1 Stelle in der Antwort zitiert', en: '1 passage cited in the answer' },
    sourcePanelMarker: { de: 'Beleg {current} von {total}', en: 'Citation {current} of {total}' },
    sourcePanelPreviousMarker: { de: 'Vorheriger Beleg', en: 'Previous citation' },
    sourcePanelNextMarker: { de: 'Nächster Beleg', en: 'Next citation' },
    sourcePanelClose: { de: 'Quelle schließen', en: 'Close source' },
    sourcePanelFullView: { de: 'Vollansicht öffnen', en: 'Open full view' },
    sourcePanelBack: { de: 'Zur Antwort', en: 'Back to answer' },
    sourcePanelDownload: { de: 'Original herunterladen', en: 'Download original' },
    sourceVersionOld: {
        de: 'Diese Antwort zitiert eine ältere Fassung. Im Thema gilt inzwischen eine neuere.',
        en: 'This answer cites an older version. The topic has a newer one now.',
    },
    sourceVersionReplaced: {
        de: 'Die zitierte Fassung wurde ersetzt. Geöffnet wird die neue Fassung, Seiten und Stellen können abweichen.',
        en: 'The cited version was replaced. The new version opens instead; pages and passages may differ.',
    },
    sourceVersionGone: {
        de: 'Diese Quelle ist nicht mehr im Thema. Die zitierten Stellen bleiben hier lesbar.',
        en: 'This source is no longer in the topic. The cited passages stay readable here.',
    },
    sourceVersionOpenNew: { de: 'Neue Fassung öffnen', en: 'Open the new version' },
    sourcePanelGap: { de: 'weitere Stellen', en: 'more content' },
    openInConfluence: { de: 'In Confluence öffnen', en: 'Open in Confluence' },
    previewWordCount: { de: '{count} Wörter', en: '{count} words' },
    followUpsLabel: { de: 'Weiterfragen', en: 'Ask a follow-up' },
    confidenceExactMatch: { de: 'wortgenau', en: 'exact match' },
    confidenceSemantic: { de: 'semantisch', en: 'semantic' },
    confidenceHints: { de: 'Hinweise', en: 'flags' },
    sourcesCount: { de: 'Quellen', en: 'Sources' },
    sendMessage: { de: 'Nachricht senden', en: 'Send message' },

    // Resize handles
    resizeLeftSidebar: { de: 'Linke Seitenleiste Größe ändern', en: 'Resize left sidebar' },
    resizeRightSidebar: { de: 'Rechte Seitenleiste Größe ändern', en: 'Resize right sidebar' },

    // KB settings errors
    embeddingModelChangeConfirm: { de: 'Das Ändern des Embedding-Modells erfordert die Neuberechnung aller Embeddings für dieses Thema. Dies wird im Hintergrund gestartet und der Fortschritt wird angezeigt. Fortfahren?', en: 'Changing the embedding model requires recalculating all embeddings for this topic. This will be started in the background and progress will be shown. Continue?' },
    settingsUpdateError: { de: 'Fehler beim Aktualisieren der Einstellungen', en: 'Error updating settings' },
    standard: { de: 'Standard', en: 'Default' },

    // Follow-up suggestions
    followUpSuggestions: { de: 'Vorgeschlagene Fragen:', en: 'Suggested questions:' },

    // Deep Analysis
    deepAnalysis: { de: 'Tiefenanalyse', en: 'Deep Analysis' },
    deepAnalysisPlaceholder: { de: 'z.B. "Vergleiche die Methodik der Hauptquellen" oder "Was sind die widersprüchlichen Ansichten zu diesem Thema?"', en: 'e.g., "Compare the methodology of the main papers" or "What are the conflicting viewpoints on this topic?"' },
    startAnalysis: { de: 'Analyse starten', en: 'Start Analysis' },
    compareSources: { de: 'Vergleiche Quellen', en: 'Compare Sources' },
    criticalAnalysis: { de: 'Kritische Analyse', en: 'Critical Analysis' },
    extractMethodology: { de: 'Methodik extrahieren', en: 'Extract Methodology' },
    summary: { de: 'Zusammenfassung', en: 'Summary' },

    // Empty sources state
    editWebResults: { de: 'Ergebnisse bearbeiten', en: 'Edit results' },
    /* Title of the web results editor; `{source}` is „Websearch“ or „Crawl“. */
    webResultsTitle: { de: '{source} – Ergebnisse', en: '{source} – results' },

    // Onboarding Tour

    // Mobile Tab Bar
    tabHistory: { de: 'Verlauf', en: 'History' },
    tabFiles: { de: 'Dateien', en: 'Files' },
    tabChat: { de: 'Chat', en: 'Chat' },

    // Footer & Legal Pages
    help: { de: 'Hilfe', en: 'Help' },
    chatBranchFailed: { de: 'Der Chat konnte nicht verzweigt werden.', en: 'The chat could not be branched.' },
    imprint: { de: 'Impressum', en: 'Imprint' },
    termsOfUse: { de: 'Nutzungsbedingungen', en: 'Terms of Use' },
    privacyPolicy: { de: 'Datenschutz', en: 'Privacy Policy' },
    accessibility: { de: 'Barrierefreiheit', en: 'Accessibility' },
    backToHome: { de: 'Zurück zur Startseite', en: 'Back to Home' },
    imprintUrl: {
        de: 'https://www.uni-giessen.de/de/ueber-uns/impressum?set_language=de',
        en: 'https://www.uni-giessen.de/en/about/imprint?set_language=en'
    },
    termsOfUseTitle: { de: 'Nutzungsbedingungen', en: 'Terms of Use' },
    privacyPolicyTitle: { de: 'Datenschutzerklärung', en: 'Privacy Policy' },
    accessibilityTitle: { de: 'Erklärung zur Barrierefreiheit', en: 'Accessibility Statement' },

    // Message Actions
    editMessage: { de: 'Nachricht bearbeiten', en: 'Edit message' },
    forkFromHere: { de: 'Von hier abzweigen', en: 'Fork from here' },
    regenerateResponse: { de: 'Antwort neu generieren', en: 'Regenerate response' },
    helpfulAnswer: { de: 'Hilfreiche Antwort', en: 'Helpful answer' },
    unhelpfulAnswer: { de: 'Nicht hilfreiche Antwort', en: 'Unhelpful answer' },

    messageActions: { de: 'Aktionen zur Nachricht', en: 'Message actions' },

    // Chat Header Tabs

    // Language Switcher
    switchLanguage: { de: 'Switch to English', en: 'Zu Deutsch wechseln' },

    // Sidebar
    // Distinct per panel (not a shared expandSidebar/collapseSidebar) so a
    // screen-reader user doesn't get two identically-named buttons — one for
    // history (left), one for sources (right).
    expandHistorySidebar: { de: 'Verlaufsleiste ausklappen', en: 'Expand history sidebar' },
    collapseHistorySidebar: { de: 'Verlaufsleiste einklappen', en: 'Collapse history sidebar' },
    expandSourcesSidebar: { de: 'Quellenleiste ausklappen', en: 'Expand sources sidebar' },
    closeSourcesCard: { de: 'Quellen schließen', en: 'Close sources' },
    collapseSourcesSidebar: { de: 'Quellenleiste einklappen', en: 'Collapse sources sidebar' },
    goToHome: { de: 'Zur Startseite', en: 'Go to home' },
    sources: { de: 'Quellen', en: 'Sources' },
    sourcesLocked: { de: 'gesperrt', en: 'locked' },
    sourcesLockedReason: { de: 'Mit deiner Rolle in diesem Thema kannst du die Quellen nicht einsehen.', en: 'Your role in this topic does not include viewing the sources.' },
    selectSource: { de: 'Quelle auswählen', en: 'Select source' },
    selectSources: { de: 'Auswählen', en: 'Select' },
    confirmSourceSelection: { de: 'Auswahl für den Chat übernehmen', en: 'Use selection in chat' },
    removeSource: { de: 'Entfernen', en: 'Remove' },
    removeSources: { de: 'Quellen entfernen', en: 'Remove sources' },
    removeSelected: { de: 'Ausgewählte entfernen', en: 'Remove selected' },
    confirmRemoveSources: { de: '{count} Quellen entfernen?', en: 'Remove {count} sources?' },
    removeSyncedSourcesNote: { de: 'Alle importierten Seiten und Dateien der Confluence- und Git-Quellen werden mit gelöscht.', en: 'All pages and files imported by the Confluence and git sources are deleted with them.' },

    // HomeView
    // Three displayed visibility states from two stored fields (visibility +
    // memberCount). visibilityShared has no {n} placeholder — t() takes no
    // interpolation args, so the count is appended outside the translation.
    visibilityPersonal: { de: 'Privat', en: 'Private' },
    visibilityShared: { de: 'Geteilt', en: 'Shared' },
    visibilityPublic: { de: 'Öffentlich', en: 'Public' },
    // KB member roles (kb_members.role) — distinct from the "Roles" (system
    // user role) keys below; roleAdmin there is the site-wide admin role,
    // not a per-KB one, so these carry a kbRole* prefix to avoid colliding.
    kbRoleView: { de: 'Leser', en: 'Viewer' },
    kbRoleEdit: { de: 'Bearbeiter', en: 'Editor' },
    kbRoleAdmin: { de: 'Admin', en: 'Admin' },
    kbRoleOwner: { de: 'Besitzer', en: 'Owner' },
    // A superadmin on a topic they hold no role in: the label instead of a role name.
    kbRoleSuperadmin: { de: 'Superadmin', en: 'Superadmin' },
    // The caller's own Berechtigung on a topic (chip in the topic bar) and
    // the preview as another role (API.md "Previewing a KB as another role").
    kbAccessChipLabel: { de: 'Deine Berechtigung: {role}. Details anzeigen', en: 'Your access: {role}. Show details' },
    kbAccessShowDetails: { de: 'Details anzeigen', en: 'Show details' },
    kbAccessHeading: { de: 'Deine Berechtigung in diesem Thema', en: 'Your access to this topic' },
    kbAccessPreviewHeading: { de: 'Du siehst das Thema als', en: 'You see this topic as' },
    kbAccessYouCan: { de: 'Du kannst', en: 'You can' },
    kbAccessNotGranted: { de: 'Nicht freigegeben', en: 'Not granted' },
    kbAccessRightAsk: { de: 'Fragen stellen und Antworten lesen', en: 'Ask questions and read the answers' },
    kbAccessRightSeeSources: { de: 'Quellenliste sehen', en: 'See the source list' },
    kbAccessRightAddSources: { de: 'Quellen hinzufügen', en: 'Add sources' },
    kbAccessRightManageSources: { de: 'Quellen bearbeiten und löschen', en: 'Edit and delete sources' },
    kbAccessRightInvite: { de: 'Personen einladen', en: 'Invite people' },
    kbAccessRightSettings: { de: 'Thema einstellen', en: 'Configure the topic' },
    kbAccessRightPreviewSources: { de: 'Quellen in der Vorschau öffnen', en: 'Open sources in the preview' },
    kbAccessRightDownloadSources: { de: 'Originale herunterladen', en: 'Download originals' },
    kbAccessRightSeeCitations: { de: 'Quellenangaben unter den Antworten', en: 'Citations below the answers' },
    kbAccessGrantedBy: { de: 'Vergeben von {name}', en: 'Granted by {name}' },
    kbAccessGrantedByRole: { de: '({role})', en: '({role})' },
    kbAccessAskForMore: { de: 'Für mehr Rechte wende dich an diese Person.', en: 'For more rights, contact this person.' },
    kbAccessOriginCreated: { de: 'Du hast dieses Thema erstellt.', en: 'You created this topic.' },
    kbAccessOriginPublic: { de: 'Öffentliches Thema: Alle Angemeldeten sind hier Leser. Niemand hat dich eigens eingeladen.', en: 'Public topic: everyone signed in is a viewer here. Nobody invited you in particular.' },
    kbAccessOriginSystemAdmin: { de: 'Als Systemadministrator bist du in öffentlichen Themen Admin, ohne Mitglied zu sein.', en: 'As a system administrator you are admin of public topics without being a member.' },
    kbAccessOriginSuperadmin: { de: 'Als Superadmin hast du in jedem Thema alle Rechte.', en: 'As a superadmin you have every right in every topic.' },
    kbAccessOriginPreview: { de: 'Die Rechte stammen aus den Berechtigungen des Themas.', en: 'The rights come from the topic’s access settings.' },
    kbAccessQualifierPublic: { de: 'öffentlich', en: 'public' },
    kbAccessQualifierSystemAdmin: { de: 'Systemadmin', en: 'system admin' },
    kbAccessQualifierSuperadmin: { de: 'Superadmin', en: 'superadmin' },
    kbPreviewAs: { de: 'Thema ansehen als', en: 'View topic as' },
    kbPreviewHint: { de: 'Zeigt das Thema genau so, wie es diese Berechtigung sieht. Du änderst dabei nichts.', en: 'Shows the topic exactly as this access level sees it. You change nothing.' },
    kbPreviewChip: { de: 'Vorschau: {role}', en: 'Preview: {role}' },
    kbPreviewBannerTitle: { de: 'Vorschau als {role}', en: 'Previewing as {role}' },
    kbPreviewBannerText: { de: 'So sehen {roles} dieses Thema. Du bleibst {role}.', en: 'This is how {roles} see this topic. You remain {role}.' },
    kbPreviewSwitch: { de: 'Als {role} ansehen', en: 'View as {role}' },
    kbPreviewEnd: { de: 'Vorschau beenden', en: 'End preview' },
    kbPreviewLabel: { de: 'Vorschau', en: 'Preview' },
    kbPreviewFailed: { de: 'Die Vorschau konnte nicht geladen werden', en: 'The preview could not be loaded' },
    kbPreviewOpen: { de: 'Ansehen', en: 'View' },
    kbPreviewOpenLabel: { de: 'Thema als {role} ansehen', en: 'View topic as {role}' },
    chatPreviewBadge: { de: 'Vorschau als {role}', en: 'Preview as {role}' },
    kbListColAccess: { de: 'Deine Berechtigung', en: 'Your access' },
    kbCardRole: { de: 'Du bist', en: 'You are' },
    copyUsername: { de: 'Benutzername kopieren', en: 'Copy username' },

    // Inline Editor
    saveAndSubmit: { de: 'Speichern & Absenden', en: 'Save & Submit' },

    // Upload
    or: { de: 'oder', en: 'or' },

    // Chart Modal
    documentAiExtraction: { de: 'Dokument (KI-Extraktion)', en: 'Document (AI extraction)' },

    // Alerts & Errors
    fileLimitReached: { de: 'Quellen-Limit pro Thema erreicht.', en: 'Source limit per topic reached.' },
    uploadFailed: { de: 'Upload fehlgeschlagen', en: 'Upload failed' },
    uploadFailedMore: { de: '{count} weitere Dateien konnten ebenfalls nicht hochgeladen werden.', en: '{count} more files could not be uploaded either.' },
    // User-facing error messages (docs/user-error-messages.md). Chosen by
    // utils/userErrors.ts from the backend's error code or the HTTP status.
    errorFileTooLarge: { de: '„{name}“ ist zu groß zum Hochladen.', en: '“{name}” is too large to upload.' },
    errorFileTooLargeLimit: { de: '„{name}“ ist zu groß (höchstens {limit}).', en: '“{name}” is too large (maximum {limit}).' },
    errorQuotaExceeded: { de: 'Dein Speicherplatz ist voll – „{name}“ wurde nicht hochgeladen.', en: 'Your storage is full – “{name}” was not uploaded.' },
    errorKbFull: { de: 'Dieses Thema hat die maximale Anzahl oder Größe an Quellen erreicht – „{name}“ wurde nicht hinzugefügt.', en: 'This topic has reached its maximum number or size of sources – “{name}” was not added.' },
    errorUnsupportedType: { de: 'Das Dateiformat von „{name}“ wird nicht unterstützt.', en: 'The file format of “{name}” is not supported.' },
    errorFileUnreadable: { de: '„{name}“ konnte nicht gelesen werden. Die Datei ist möglicherweise beschädigt.', en: '“{name}” could not be read. The file may be damaged.' },
    errorNoText: { de: 'In „{name}“ wurde kein Text gefunden.', en: 'No text was found in “{name}”.' },
    errorEmptyFile: { de: '„{name}“ ist leer.', en: '“{name}” is empty.' },
    errorFileNameTooLong: { de: 'Der Dateiname ist zu lang. Benenne die Datei um und lade sie erneut hoch.', en: 'The file name is too long. Rename the file and upload it again.' },
    errorParseTimeout: { de: 'Das Lesen von „{name}“ hat zu lange gedauert. Bitte versuche es erneut.', en: 'Reading “{name}” took too long. Please try again.' },
    errorAlreadyInKb: { de: '„{name}“ ist bereits in diesem Thema.', en: '“{name}” is already in this topic.' },
    errorTooLongForContext: { de: '„{name}“ ist zu lang, um im Chat als Kontext mitgelesen zu werden. Füge die Datei stattdessen als Quelle zum Thema hinzu.', en: '“{name}” is too long to be read as context in the chat. Add the file to the topic as a source instead.' },
    errorUploadFailed: { de: '„{name}“ konnte nicht hochgeladen werden.', en: 'Could not upload “{name}”.' },
    errorForbidden: { de: 'Dafür fehlt dir die Berechtigung.', en: 'You don’t have permission to do this.' },
    errorRateLimited: { de: 'Zu viele Anfragen – bitte warte einen Moment.', en: 'Too many requests – please wait a moment.' },
    errorServiceUnavailable: { de: 'Der Dienst ist gerade nicht erreichbar. Bitte versuche es später erneut.', en: 'The service is currently unavailable. Please try again later.' },
    errorUnexpected: { de: 'Ein unerwarteter Fehler ist aufgetreten. Bitte versuche es erneut.', en: 'An unexpected error occurred. Please try again.' },
    errorAnswerTimeout: { de: 'Die Antwort hat zu lange gedauert. Bitte versuche es erneut.', en: 'The answer took too long. Please try again.' },
    errorAnswerFailed: { de: 'Die Antwort konnte nicht vollständig erstellt werden. Bitte versuche es erneut.', en: 'The answer could not be completed. Please try again.' },
    chatAttachmentsUnusable: { de: 'Ein angehängtes Dokument kann nicht verwendet werden. Entferne es und sende erneut.', en: 'An attached document cannot be used. Remove it and send again.' },
    // Document comparison (in-chat attachment)
    contextWindowPlaceholder: { de: 'Kontext (Tokens)', en: 'Context (tokens)' },
    contextWindowFor: { de: 'Kontextfenster für {name}', en: 'Context window for {name}' },
    contextWindowHelp: { de: 'Kontextfenster des Modells in Tokens. Bestimmt, wie viel angehängte Dokumente im Chat umfassen dürfen. Leer = unbekannt (dann gilt ein vorsichtiger Standardwert).', en: 'The model’s context window in tokens. Sets how much attached documents in the chat may hold. Empty = unknown (a cautious default applies).' },
    detectContextWindows: { de: 'Kontextfenster ermitteln', en: 'Detect context windows' },
    contextWindowDetected: { de: '{n} Kontextfenster übernommen – bitte speichern.', en: '{n} context windows filled in – please save.' },
    contextWindowNoneDetected: { de: 'Der Anbieter meldet keine neuen Kontextfenster.', en: 'The provider reports no new context windows.' },
    contextWindowDetectFailed: { de: 'Kontextfenster konnten nicht ermittelt werden.', en: 'Could not detect the context windows.' },
    chatAttachmentsLabel: { de: 'Angehängte Dateien', en: 'Attached files' },
    chatAttachmentUploading: { de: 'Wird hochgeladen', en: 'Uploading' },
    uploadStorageNoticeTitle: { de: 'Speicherung hochgeladener Dokumente', en: 'Storage of uploaded documents' },
    uploadStorageNoticeAccept: { de: 'Verstanden', en: 'Understood' },
    uploadStorageNoticeChat: { de: 'Ein Anhang bleibt gespeichert, solange ein Chat ihn enthält. Löschst du den Chat oder wird dein Account gelöscht, wird er mitgelöscht. Nicht gesendete Anhänge werden automatisch gelöscht, frühestens nach 24 Stunden.', en: 'An attachment stays stored as long as a chat contains it. It is deleted when you delete the chat or your account is deleted. Attachments you do not send are deleted automatically, after 24 hours at the earliest.' },
    uploadStorageNoticeSource: { de: 'Als Quelle hochgeladene Dokumente bleiben gespeichert, bis dein Account gelöscht wird. Entfernst du eine Quelle aus einem Thema, verschwindet sie nur aus diesem Thema; das Dokument selbst bleibt gespeichert.', en: 'Documents you upload as sources stay stored until your account is deleted. Removing a source from a topic only removes it from that topic; the document itself stays stored.' },
    chatAttachmentsStillUploading: { de: 'Die Anhänge werden noch hochgeladen – bitte kurz warten.', en: 'The attachments are still uploading – please wait a moment.' },
    chatAttachmentsTooLongTogether: { de: 'Die angehängten Dateien sind zusammen zu lang, um im Chat als Kontext mitgelesen zu werden. Entferne eine Datei und sende erneut.', en: 'Together, the attached files are too long to be read as context in the chat. Remove a file and send again.' },
    chatAttachmentRemoveHint: { de: 'Entferne die Datei und sende erneut.', en: 'Remove the file and send again.' },
    chatAttachmentsRemoveFailed: { de: 'Entferne zuerst die Anhänge, die nicht hochgeladen werden konnten.', en: 'Remove the attachments that could not be uploaded first.' },
    deleteFileError: { de: 'Fehler beim Löschen der Quelle', en: 'Error deleting source' },
    downloadFileError: { de: 'Fehler beim Herunterladen der Quelle. Bitte stelle sicher, dass du angemeldet bist.', en: 'Error downloading source. Please make sure you are logged in.' },
    downloadFailed: { de: 'Download fehlgeschlagen', en: 'Download failed' },
    addTextFailed: { de: 'Text hinzufügen fehlgeschlagen', en: 'Failed to add text' },
    deleteKBError: { de: 'Fehler beim Löschen des Themas', en: 'Error deleting topic' },
    deleteChatError: { de: 'Fehler beim Löschen des Chats', en: 'Error deleting chat' },
    removeShareError: { de: 'Fehler beim Entfernen der Freigabe', en: 'Error removing share' },
    fieldRequired: { de: 'Dieses Feld ist erforderlich', en: 'This field is required' },

    // Chat errors
    chatMessagesUnavailable: { de: 'Wir konnten die Nachrichten nicht laden.', en: 'We couldn’t load the messages.' },
    chatReloadMessages: { de: 'Nachrichten erneut laden', en: 'Reload messages' },
    chatLoadingMessages: { de: 'Nachrichten werden geladen.', en: 'Loading messages.' },
    chatLoadError: { de: 'Fehler beim Laden des Chat-Verlaufs', en: 'Error loading chat history' },
    chatTurnBusy: { de: 'In diesem Chat läuft bereits eine Antwort.', en: 'An answer is already running in this chat.' },
    chatTurnLimit: { de: 'Zu viele deiner Antworten warten schon. Warte, bis eine fertig ist.', en: 'Too many of your answers are already waiting. Wait for one to finish.' },
    chatTurnConfigUnavailable: { de: 'Der Chat ist vorübergehend nicht verfügbar. Versuche es erneut.', en: 'Chat is temporarily unavailable. Try again.' },
    chatTurnOpenRunning: { de: 'Laufende Antwort öffnen', en: 'Open running answer' },
    chatTurnRunning: { de: 'Antwort wird erstellt', en: 'Answer in progress' },
    chatTurnNeedsInput: { de: 'Wartet auf deine Antwort', en: 'Waiting for your answer' },
    chatTurnUnread: { de: 'Neue Antwort', en: 'New answer' },
    chatMarkedUnread: { de: 'Ungelesen', en: 'Unread' },
    markChatUnread: { de: 'Als ungelesen markieren', en: 'Mark as unread' },
    markChatRead: { de: 'Als gelesen markieren', en: 'Mark as read' },
    chatReadStateError: { de: 'Der Lesestatus konnte nicht geändert werden.', en: 'Could not change the read status.' },
    chatTurnFailedUnread: { de: 'Neue fehlgeschlagene Antwort', en: 'New failed answer' },
    chatTurnStopped: { de: 'Die Antwort wurde gestoppt.', en: 'The answer was stopped.' },
    chatTurnQueued: { de: 'In der Warteschlange. Die Antwort startet, sobald eine deiner anderen Antworten fertig ist.', en: 'Queued. This answer starts as soon as one of your other answers is finished.' },
    chatTurnInterrupted: { de: 'Die Antwort wurde unterbrochen, weil die Verbindung zum Server unterbrochen wurde.', en: 'The answer was interrupted because the connection to the server was lost.' },
    chatTurnTimeout: { de: 'Die Antwort wurde abgebrochen, weil das Zeitlimit erreicht wurde.', en: 'The answer was cut short because it reached the time limit.' },
    chatTurnError: { de: 'Die Antwort konnte wegen eines Fehlers nicht vollständig erstellt werden.', en: 'An error prevented the answer from being completed.' },
    chatTurnRetry: { de: 'Erneut versuchen', en: 'Retry' },
    chatTurnStop: { de: 'Antwort stoppen', en: 'Stop answer' },
    chatTurnStopping: { de: 'Antwort wird gestoppt', en: 'Stopping answer' },
    chatTurnStopFailed: { de: 'Die Antwort konnte nicht gestoppt werden. Versuche es erneut.', en: 'The answer could not be stopped. Try again.' },
    chatSendError: { de: 'Fehler beim Senden der Nachricht', en: 'Error sending message' },
    noReaderError: { de: 'Kein Reader gefunden', en: 'No reader found' },
    aiGenericError: { de: 'Entschuldigung, es ist ein Fehler aufgetreten. Bitte versuche es erneut.', en: 'Sorry, an error occurred. Please try again.' },

    // Web tools errors
    previewLoadError: { de: 'Fehler beim Laden der Vorschau', en: 'Error loading preview' },
    taskFailed: { de: 'Aufgabe fehlgeschlagen', en: 'Task failed' },
    addSourcesFailed: { de: 'Hinzufügen fehlgeschlagen', en: 'Failed to add sources' },
    sourcesAddedProcessing: { de: 'Quellen hinzugefügt und Verarbeitung gestartet!', en: 'Sources added and processing started!' },

    // Data loading errors
    chatListLoadError: { de: 'Fehler beim Laden der Chat-Liste', en: 'Error loading chat list' },
    researchLoadError: { de: 'Fehler beim Laden der Recherche-Sitzung', en: 'Error loading research session' },
    feedbackError: { de: 'Feedback konnte nicht gesendet werden', en: 'Failed to submit feedback' },
    feedbackCommentPlaceholder: { de: 'Optionaler Kommentar (max. 2000 Zeichen)', en: 'Optional comment (max 2000 chars)' },
    feedbackCommentSubmit: { de: 'Senden', en: 'Send' },
    feedbackCommentToggleAria: { de: 'Kommentar hinzufügen', en: 'Add comment' },
    feedbackTitlePositive: { de: 'Was war an dieser Antwort gut?', en: 'What was good about this answer?' },
    feedbackTitleNegative: { de: 'Was könnte an dieser Antwort besser sein?', en: 'What could be better about this answer?' },
    filesFetchError: { de: 'Fehler beim Laden der Quellen', en: 'Error loading sources' },
    kbFetchError: { de: 'Fehler beim Laden der Themen', en: 'Error loading topics' },
    kbCreateError: { de: 'Fehler beim Erstellen des Themas', en: 'Error creating topic' },
    rssFetchError: { de: 'Fehler beim Laden der RSS-Feeds', en: 'Error loading RSS feeds' },
    configsFetchError: { de: 'Fehler beim Laden der Konfigurationen', en: 'Error loading configurations' },
    sharesFetchError: { de: 'Fehler beim Laden der Freigaben', en: 'Error loading shares' },
    pageLoadError: { de: 'Seite konnte nicht geladen werden', en: 'Failed to load page' },
    pdfLoadError: { de: 'Fehler beim Laden der PDF-Datei', en: 'Error loading PDF file' },
    pdfLoading: { de: 'PDF wird geladen…', en: 'Loading PDF…' },
    zoomIn: { de: 'Vergrößern', en: 'Zoom in' },
    zoomOut: { de: 'Verkleinern', en: 'Zoom out' },
    previousPage: { de: 'Vorherige Seite', en: 'Previous page' },
    nextPage: { de: 'Nächste Seite', en: 'Next page' },
    fullscreen: { de: 'Vollbild', en: 'Full screen' },
    exitFullscreen: { de: 'Vollbild beenden', en: 'Exit full screen' },
    contentFetchFallback: { de: 'Vollständiger Inhalt konnte nicht geladen werden. Vorschau wird stattdessen verwendet.', en: 'Could not load full content. Using preview instead.' },

    // Admin errors
    settingsSaved: { de: 'Einstellungen erfolgreich gespeichert', en: 'Settings saved successfully' },
    settingsSaveError: { de: 'Fehler beim Speichern der Einstellungen', en: 'Error saving settings' },
    userDeleteError: { de: 'Fehler beim Löschen des Benutzers', en: 'Error deleting user' },
    reembedError: { de: 'Fehler beim Starten der Neueinbettung', en: 'Failed to trigger re-embedding' },
    providersFetchError: { de: 'Fehler beim Laden der Provider', en: 'Error loading providers' },
    usersFetchError: { de: 'Fehler beim Laden der Benutzer', en: 'Error loading users' },
    roleChangeError: { de: 'Fehler beim Ändern der Rolle', en: 'Error changing role' },
    previewNotSupported: { de: 'Für dieses Dateiformat gibt es keine Vorschau. Bitte lade die Datei herunter, um sie anzusehen.', en: 'There is no preview for this file format. Please download the file to view it.' },
    siteConfigFetchError: { de: 'Fehler beim Laden der Einstellungen', en: 'Error loading settings' },
    saveFailed: { de: 'Speichern fehlgeschlagen', en: 'Save failed' },
    connectionTestFailed: { de: 'Verbindungstest fehlgeschlagen', en: 'Connection test failed' },
    deleteError: { de: 'Fehler beim Löschen', en: 'Error deleting' },
    activationError: { de: 'Aktivierung fehlgeschlagen', en: 'Activation failed' },
    dashboardLoadError: { de: 'Fehler beim Laden der Dashboard-Daten', en: 'Failed to load dashboard data' },
    metricsFetchError: { de: 'Fehler beim Laden der Metriken', en: 'Error loading metrics' },
    historicalDataError: { de: 'Fehler beim Laden der historischen Daten', en: 'Error loading historical data' },

    // Admin confirmations
    confirmPromoteUser: { de: 'Bist du sicher, dass du diesen Benutzer zum Admin befördern möchtest?', en: 'Are you sure you want to promote this user to admin?' },
    confirmDemoteUser: { de: 'Bist du sicher, dass du diesen Benutzer zum normalen Nutzer herabstufen möchtest?', en: 'Are you sure you want to demote this user to regular user?' },
    confirmDeleteUser: { de: 'Bist du sicher, dass du den Benutzer @{username} unwiderruflich löschen möchtest? Alle zugehörigen Daten gehen verloren.', en: 'Are you sure you want to permanently delete user @{username}? All associated data will be lost.' },
    confirmDeleteConfig: { de: 'Bist du sicher, dass du diese Konfiguration löschen möchtest?', en: 'Are you sure you want to delete this configuration?' },
    confirmDeleteProvider: { de: 'Bist du sicher, dass du diesen Anbieter löschen möchtest?', en: 'Are you sure you want to delete this provider?' },
    confirmReembedAll: { de: 'Alle Quellen in allen Themen werden neu verarbeitet. Das kann lange dauern und beeinträchtigt vorübergehend die Suchqualität.\n\nBist du sicher?', en: 'This will re-process all sources across ALL topics. This may take a long time and will temporarily affect search quality.\n\nAre you sure you want to continue?' },
    globalKbDeleteError: { de: 'Fehler beim Löschen des globalen Themas', en: 'Error deleting global topic' },
    adminKbEditMemberRole: { de: 'Du bist Mitglied dieses Themas mit einer niedrigeren Rolle, und die gilt hier. Um es als Admin zu bearbeiten, lass deine Rolle im Thema anheben oder verlasse es.', en: 'You are a member of this topic with a lower role, and that role applies here. Ask a topic admin to raise it, or leave the topic to edit it as an admin.' },
    adminKbEditPreviewActive: { de: 'Für dieses Thema läuft gerade eine Vorschau. Beende sie, um seine Einstellungen zu bearbeiten.', en: 'A preview of this topic is running. End it to edit the topic settings.' },

    // Export errors
    docxExportFailed: { de: 'DOCX-Export fehlgeschlagen', en: 'DOCX export failed' },

    // Misc errors
    clipboardCopyFailed: { de: 'Kopieren in die Zwischenablage fehlgeschlagen', en: 'Failed to copy to clipboard' },
    addSourcesPartialFail: { de: '{count} Quelle(n) konnten nicht hinzugefügt werden', en: '{count} source(s) could not be added' },

    // API Keys
    apiKeys: { de: 'API-Schlüssel', en: 'API Keys' },
    apiKeysDescription: { de: 'Verwalte deine API-Schlüssel für den programmatischen Zugriff', en: 'Manage your API keys for programmatic access' },
    apiKeyNamePlaceholder: { de: 'Name des API-Schlüssels', en: 'API key name' },
    apiKeyCreated: { de: 'Neuer API-Schlüssel erstellt', en: 'New API key created' },
    apiKeyCopyWarning: { de: 'Kopiere diesen Schlüssel jetzt. Er wird nicht erneut angezeigt.', en: 'Copy this key now. It will not be shown again.' },
    apiKeyHide: { de: 'Ausblenden', en: 'Hide' },
    apiKeyShow: { de: 'Anzeigen', en: 'Show' },
    apiKeyNone: { de: 'Noch keine API-Schlüssel vorhanden.', en: 'No API keys yet.' },
    apiKeyLoadError: { de: 'API-Schlüssel konnten nicht geladen werden.', en: 'Failed to load API keys.' },
    apiKeyCreateError: { de: 'API-Schlüssel konnte nicht erstellt werden.', en: 'Failed to create API key.' },
    apiKeyDeleteError: { de: 'API-Schlüssel konnte nicht gelöscht werden.', en: 'Failed to delete API key.' },
    apiKeyDeleteConfirm: { de: 'API-Schlüssel wirklich löschen? Diese Aktion kann nicht rückgängig gemacht werden.', en: 'Delete this API key? This action cannot be undone.' },
    apiKeyColumnName: { de: 'Name', en: 'Name' },
    apiKeyColumnKey: { de: 'Schlüssel', en: 'Key' },
    apiKeyColumnCreated: { de: 'Erstellt', en: 'Created' },
    apiKeyColumnLastUsed: { de: 'Zuletzt genutzt', en: 'Last used' },
    creating: { de: 'Erstelle...', en: 'Creating...' },
    create: { de: 'Erstellen', en: 'Create' },
    loading: { de: 'Lade...', en: 'Loading...' },

    // Roles
    roleUser: { de: 'Nutzer', en: 'User' },
    roleApiUser: { de: 'API-Nutzer', en: 'API User' },
    roleAdmin: { de: 'Admin', en: 'Admin' },
    roleSuperAdmin: { de: 'Superadmin', en: 'Superadmin' },
    promoteToApiUser: { de: 'Zum API-Nutzer befördern', en: 'Promote to API User' },
    promoteToAdmin: { de: 'Zum Admin befördern', en: 'Promote to Admin' },
    demoteToUser: { de: 'Zum Nutzer herabstufen', en: 'Demote to User' },
    demoteToApiUser: { de: 'Zum API-Nutzer herabstufen', en: 'Demote to API User' },

    // Confluence
    confluenceSettings: { de: 'Confluence', en: 'Confluence' },
    confluenceEnabled: { de: 'Confluence-Integration aktivieren', en: 'Enable Confluence Integration' },
    confluenceBaseUrl: { de: 'Confluence-Basis-URL', en: 'Confluence Base URL' },
    confluenceBaseUrlPlaceholder: { de: 'https://confluence.example.com', en: 'https://confluence.example.com' },
    gitRepoSettings: { de: 'Git-Repository', en: 'Git Repository' },
    gitRepoEnabled: { de: 'Git-Repository-Quellen aktivieren', en: 'Enable Git Repository sources' },
    gitRepoEnabledHelp: { de: 'Blendet den „Git-Repository"-Button im Quellenbereich ein. Öffentliche/private Repos werden via go-git geklont; Text- und Code-Dateien werden indexiert.', en: 'Shows the "Git Repository" button in the Sources area. Public/private repos are cloned via go-git; text and code files are indexed.' },
    confluenceConnected: { de: 'Confluence verbunden', en: 'Confluence connected' },
    confluenceSourceAdded: { de: 'Confluence-Quelle hinzugefügt', en: 'Confluence source added' },
    sourceNamePrompt: { de: 'Name der Quelle (leer lassen für den Namen aus Confluence)', en: 'Source name (leave empty for the name from Confluence)' },
    sourceNameTooLong: { de: 'Der Name darf höchstens 200 Zeichen lang sein.', en: 'The name can be at most 200 characters long.' },
    confluenceSourceUpdated: { de: 'Confluence-Quelle aktualisiert', en: 'Confluence source updated' },
    confluenceSourceDeleted: { de: 'Confluence-Quelle gelöscht', en: 'Confluence source deleted' },
    confluenceSyncTriggered: { de: 'Synchronisierung gestartet', en: 'Sync triggered' },
    confluenceSourceAddFailed: { de: 'Die Confluence-Quelle konnte nicht hinzugefügt werden.', en: 'Could not add the Confluence source.' },
    confluenceSourceUpdateFailed: { de: 'Die Confluence-Quelle konnte nicht geändert werden.', en: 'Could not update the Confluence source.' },
    confluenceSourceDeleteFailed: { de: 'Die Confluence-Quelle konnte nicht entfernt werden.', en: 'Could not remove the Confluence source.' },
    confluenceSyncFailed: { de: 'Die Synchronisierung der Confluence-Quelle konnte nicht gestartet werden.', en: 'Could not start syncing the Confluence source.' },
    confluenceSourceConnectionMissing: { de: 'Keine Confluence-Verbindung: Die Seiten bleiben erhalten, werden aber nicht mehr aktualisiert. Wer die Quelle angelegt hat, kann sie mit einem neuen Confluence-Token in den eigenen Einstellungen wieder verbinden. Geht das nicht mehr, entferne die Quelle und füge sie neu hinzu.', en: 'No Confluence connection: the pages are kept but no longer updated. Whoever added the source can reconnect it with a new Confluence token in their settings. If that is no longer possible, remove the source and add it again.' },
    confluenceSourceConnectionError: { de: 'Die Confluence-Verbindung ist ungültig: Die Seiten bleiben erhalten, werden aber nicht mehr aktualisiert. Wer die Quelle angelegt hat, muss das Confluence-Token in den eigenen Einstellungen erneuern.', en: 'The Confluence connection is not valid: the pages are kept but no longer updated. Whoever added the source has to renew the Confluence token in their settings.' },
    confluenceSourceScopeInaccessible: { de: 'Der Confluence-Zugang der Quelle reicht nicht mehr bis zu diesem Bereich. Seine Seiten wurden aus dem Thema entfernt.', en: 'The source\'s Confluence account can no longer reach this space or page. Its pages were removed from the topic.' },
    confluenceSourceSyncError: { de: 'Die Confluence-Quelle konnte nicht synchronisiert werden. Prüfe deine Confluence-Verbindung.', en: 'The Confluence source could not be synced. Check your Confluence connection.' },
    confluenceSpacesLoadError: { de: 'Die Confluence-Bereiche konnten nicht geladen werden.', en: 'Could not load the Confluence spaces.' },
    confluencePagesLoadError: { de: 'Die Confluence-Seiten konnten nicht geladen werden.', en: 'Could not load the Confluence pages.' },
    confluence: { de: 'Confluence', en: 'Confluence' },
    connectToConfluence: { de: 'Mit Confluence verbinden', en: 'Connect to Confluence' },
    confluencePatLabel: { de: 'Persönlicher Zugriffsschlüssel', en: 'Personal Access Token' },
    confluencePatHelp: { de: 'Sie benötigen einen persönlichen Zugriffsschlüssel.', en: 'You need a Personal Access Token to connect.' },
    confluencePatHowTo: { de: 'So erstellen Sie einen Token', en: 'How to create a token' },
    confluencePatStep1: { de: 'Gehen Sie zu Ihrem Confluence-Profil → Einstellungen', en: 'Go to your Confluence profile → Settings' },
    confluencePatStep2: { de: 'Klicken Sie auf "Persönliche Zugriffsschlüssel"', en: 'Click "Personal Access Tokens"' },
    confluencePatStep3: { de: 'Erstellen Sie einen neuen Token und kopieren Sie ihn', en: 'Create a new token and copy it' },
    connect: { de: 'Verbinden', en: 'Connect' },
    selectSpace: { de: 'Space auswählen', en: 'Select a space' },
    entireSpace: { de: 'Gesamter Space', en: 'Entire space' },
    specificPageTree: { de: 'Bestimmter Seitenbaum', en: 'Specific page tree' },
    selectRootPage: { de: 'Stammseite auswählen', en: 'Select root page' },
    includeAttachments: { de: 'Anhänge einbeziehen', en: 'Include attachments' },
    syncScheduleLabel: { de: 'Synchronisation', en: 'Synchronization' },
    syncScheduleManual: { de: 'Nur manuell', en: 'Manual only' },
    syncScheduleDaily: { de: 'Täglich (nachts)', en: 'Daily (overnight)' },
    syncScheduleWeekly: { de: 'Wöchentlich (nachts)', en: 'Weekly (overnight)' },
    nextSync: { de: 'Nächste Synchronisation', en: 'Next sync' },
    addConfluenceSource: { de: 'Quelle hinzufügen', en: 'Add Source' },
    confluenceSelectedPages: { de: 'Seitenbäume ausgewählt', en: 'page trees selected' },
    confluenceNotEnabled: { de: 'Confluence-Integration ist nicht aktiviert. Kontaktieren Sie Ihren Administrator.', en: 'Confluence integration is not enabled. Contact your administrator.' },
    confluenceTokenInvalidTitle: { de: 'Confluence-Token funktioniert nicht', en: "Your Confluence token doesn't work" },
    confluenceTokenInvalidHelp: {
        de: 'Confluence hat den gespeicherten Token abgelehnt. Er wurde möglicherweise widerrufen, ist abgelaufen oder wurde nach einer Passwortänderung ungültig. Bitte fügen Sie unten einen neuen persönlichen Zugriffsschlüssel ein.',
        en: 'Confluence rejected the saved token. It may have been revoked, expired, or invalidated after a password change. Please paste a new Personal Access Token below.'
    },
    confluenceRetryAfterReconnect: { de: 'Mit neuem Token erneut versuchen', en: 'Retry with new token' },
    searchSpacesPlaceholder: { de: 'Spaces durchsuchen…', en: 'Search spaces…' },
    searchPagesPlaceholder: { de: 'Seiten durchsuchen…', en: 'Search pages…' },
    noMatches: { de: 'Keine Treffer', en: 'No matches' },
    confluenceProfileTitle: { de: 'Confluence-Verbindung', en: 'Confluence Connection' },
    confluenceProfileDescription: { de: 'Verbinden Sie Ihren Confluence-Account mit einem persönlichen Zugriffsschlüssel.', en: 'Connect your Confluence account using a Personal Access Token.' },
    confluenceProfileLoadError: { de: 'Confluence-Verbindung konnte nicht geladen werden.', en: 'Failed to load Confluence connection.' },
    confluenceProfileSaved: { de: 'Confluence-Token gespeichert.', en: 'Confluence token saved.' },
    confluenceProfileVerified: { de: 'Confluence-Verbindung erfolgreich verifiziert.', en: 'Confluence connection verified successfully.' },
    confluenceProfileVerifyFailed: { de: 'Confluence-Verbindung konnte nicht verifiziert werden.', en: 'Confluence connection verification failed.' },
    confluenceProfileSaveError: { de: 'Die Confluence-Verbindung konnte nicht gespeichert werden.', en: 'Could not save the Confluence connection.' },
    confluenceProfileDeleteError: { de: 'Die Confluence-Verbindung konnte nicht entfernt werden.', en: 'Could not remove the Confluence connection.' },
    confluenceProfileTokenUnreadable: { de: 'Dein gespeichertes Token kann nicht mehr gelesen werden. Gib es erneut ein.', en: 'Your saved token can no longer be read. Enter it again.' },
    confluenceProfileConnectionFailed: { de: 'Die Verbindung zu Confluence funktioniert nicht. Prüfe dein Token.', en: 'The connection to Confluence is not working. Check your token.' },
    confluenceProfileDeleted: { de: 'Confluence-Verbindung entfernt.', en: 'Confluence connection removed.' },
    confluenceProfileDeleteConfirm: { de: 'Confluence-Verbindung wirklich entfernen? Deine Confluence-Quellen behalten ihre Seiten, werden aber nicht mehr synchronisiert, bis du ein neues Token hinterlegst.', en: 'Remove Confluence connection? Your Confluence sources keep their pages but stop syncing until you add a token again.' },
    confluenceProfileStatusActive: { de: 'Verbunden', en: 'Connected' },
    confluenceProfileStatusError: { de: 'Verbindungsfehler', en: 'Connection error' },
    confluenceProfileToken: { de: 'Token', en: 'Token' },
    confluenceProfileLastVerified: { de: 'Zuletzt verifiziert', en: 'Last verified' },
    confluenceProfileChangeToken: { de: 'Token ändern', en: 'Change token' },
    confluenceProfileVerify: { de: 'Verifizieren', en: 'Verify' },
    confluenceProfileVerifying: { de: 'Verifiziere...', en: 'Verifying...' },
    saving: { de: 'Speichern...', en: 'Saving...' },
    lastSynced: { de: 'Zuletzt synchronisiert', en: 'Last synced' },
    pages: { de: 'Seiten', en: 'pages' },
    filesProcessed: { de: 'Dateien verarbeitet', en: 'files processed' },
    syncing: { de: 'Synchronisierung', en: 'Syncing' },

    // Git Repository
    gitRepo: { de: 'Git-Repository', en: 'Git Repository' },
    gitRepoDesc: { de: 'Ein Git-Repository als Quelle hinzufügen. Alle Text- und Code-Dateien werden indexiert.', en: 'Add a git repository as a source. All text and code files are indexed.' },
    gitRepoPublic: { de: 'Öffentlich', en: 'Public' },
    gitRepoPrivate: { de: 'Privat', en: 'Private' },
    gitRepoUrl: { de: 'Repository-URL', en: 'Repository URL' },
    gitRepoToken: { de: 'Access-Token', en: 'Access token' },
    gitRepoBranchPlaceholder: { de: 'Standard-Branch', en: 'default branch' },
    gitRepoBranchLabel: { de: 'Branch', en: 'Branch' },
    gitRepoBranchDefaultOption: { de: '{branch} (Standard)', en: '{branch} (default)' },
    gitRepoLookupChecking: { de: 'Repository wird geprüft …', en: 'Checking repository …' },
    gitRepoLookupFound: { de: 'Repository gefunden · {n} Branches', en: 'Repository found · {n} branches' },
    gitRepoLookupTruncated: { de: '(die ersten 500)', en: '(first 500)' },
    gitRepoBranchOther: { de: 'Anderer Branch (nicht in der Liste)', en: 'Other branch (not in the list)' },
    gitRepoLookupNotFound: { de: 'Kein Repository unter dieser Adresse. Ist es privat, „Privat“ wählen und ein Access-Token angeben.', en: 'No repository at this address. If it is private, choose "Private" and enter an access token.' },
    gitRepoLookupAuthFailed: { de: 'Das Access-Token wurde abgelehnt.', en: 'The access token was rejected.' },
    gitRepoLookupEmpty: { de: 'Das Repository hat noch keine Commits.', en: 'The repository has no commits yet.' },
    gitRepoLookupUnreachable: { de: 'Das Repository ist nicht erreichbar.', en: 'The repository could not be reached.' },
    gitRepoLookupCheckFailed: { de: 'Das Repository konnte gerade nicht geprüft werden.', en: 'The repository could not be checked right now.' },
    gitRepoUrlShortened: { de: 'Auf die Repository-Adresse gekürzt.', en: 'Shortened to the repository address.' },
    gitRepoUrlRemoved: { de: 'Entfernt:', en: 'Removed:' },
    gitRepoBranchFromUrl: { de: 'Branch „{branch}“ aus dem Link übernommen', en: 'Branch "{branch}" taken from the link' },
    addGitRepo: { de: 'Repository hinzufügen', en: 'Add repository' },
    gitRepoSourceAdded: { de: 'Git-Repository hinzugefügt', en: 'Git repository added' },
    gitRepoSourceDeleted: { de: 'Git-Quelle gelöscht', en: 'Git source deleted' },
    gitRepoSourceUpdated: { de: 'Git-Quelle aktualisiert', en: 'Git source updated' },
    gitRepoSyncTriggered: { de: 'Synchronisierung gestartet', en: 'Sync triggered' },
    gitRepoAddFailed: { de: 'Das Git-Repository konnte nicht hinzugefügt werden.', en: 'Could not add the Git repository.' },
    gitRepoUpdateFailed: { de: 'Die Git-Quelle konnte nicht geändert werden.', en: 'Could not update the Git source.' },
    gitRepoDeleteFailed: { de: 'Die Git-Quelle konnte nicht entfernt werden.', en: 'Could not remove the Git source.' },
    gitRepoSyncFailed: { de: 'Die Synchronisierung des Git-Repositorys konnte nicht gestartet werden.', en: 'Could not start syncing the Git repository.' },
    gitRepoSyncError: { de: 'Das Repository konnte nicht synchronisiert werden. Prüfe die Adresse und das Zugriffstoken.', en: 'The repository could not be synced. Check the address and the access token.' },
    gitFiles: { de: 'Dateien', en: 'files' },

    // Profile
    profileProviderNotice: {
        de: 'Name und E-Mail-Adresse kommen von deinem Login-Anbieter und werden bei jeder Anmeldung aktualisiert. Ändern kannst du sie nur dort.',
        en: 'Name and e-mail address come from your login provider and are updated at every sign-in. You can only change them there.',
    },
    firstName: { de: 'Vorname', en: 'First name' },
    lastName: { de: 'Nachname', en: 'Last name' },
    emailAddress: { de: 'E-Mail Adresse', en: 'Email address' },

    // Admin UI
    adminDashboard: { de: 'Admin-Dashboard', en: 'Admin Dashboard' },
    adminSubtitle: { de: 'Systemkonfiguration und Benutzerverwaltung', en: 'System configuration and user management' },

    // Admin Tabs
    adminTabAiModels: { de: 'KI-Modelle', en: 'AI Models' },
    adminTabAuth: { de: 'Auth-Anbieter', en: 'Auth Providers' },
    adminTabUsers: { de: 'Benutzer', en: 'Users' },
    adminTabSearch: { de: 'Suchanbieter', en: 'Search Providers' },
    adminTabAgents: { de: 'Agenten', en: 'Agents' },
    adminTabSettings: { de: 'Einstellungen', en: 'Settings' },
    adminTabHealth: { de: 'System Health', en: 'System Health' },
    adminTabKbOverview: { de: 'Themen-Übersicht', en: 'Topic Overview' },
    adminTabGlobalKbs: { de: 'Globale Themen', en: 'Global Topics' },
    adminTabTemplates: { de: 'Vorlagen', en: 'Templates' },
    // „Vorlagen" › Rollen: the template roles every topic can use (AdminTemplatesTab).
    tplTabRoles: { de: 'Rollen', en: 'Roles' },
    tplRolesIntro: { de: 'Die Rollen, die jedes Thema verwenden kann. Die Standardrolle bekommt jedes neue Thema; die Farben zeigt die Rollenkarte auf der Startseite.', en: 'The roles every topic can use. Every new topic starts with the default role; the colours show on the role card on the start page.' },
    tplDefault: { de: 'Standardrolle', en: 'Default role' },
    tplDefaultHelp: { de: 'Mit dieser Rolle startet jedes neue Thema. Es gibt genau eine.', en: 'Every new topic starts with this role. There is exactly one.' },
    tplDefaultAlwaysOn: { de: 'Die Standardrolle ist immer verfügbar.', en: 'The default role is always available.' },
    tplDisabled: { de: 'Deaktiviert', en: 'Disabled' },
    tplEnabled: { de: 'Verfügbar', en: 'Available' },
    tplEnabledHelp: { de: 'Aus: wird nicht mehr zur Auswahl angeboten. Themen, die sie verwenden, behalten sie.', en: 'Off: no longer offered for selection. Topics that use it keep it.' },
    tplNoDescription: { de: 'Keine Beschreibung', en: 'No description' },
    tplUsedBy: { de: 'Verwendet in {n} Themen', en: 'Used in {n} topics' },
    tplUsedByOne: { de: 'Verwendet in 1 Thema', en: 'Used in 1 topic' },
    tplActionsFor: { de: 'Aktionen für {name}', en: 'Actions for {name}' },
    tplMakeDefault: { de: 'Als Standardrolle festlegen', en: 'Make default role' },
    tplDisable: { de: 'Deaktivieren', en: 'Disable' },
    tplEnable: { de: 'Aktivieren', en: 'Enable' },
    tplDeleteInUse: { de: 'Löschen (wird verwendet)', en: 'Delete (in use)' },
    tplDeleteConfirm: { de: 'Rolle „{name}“ löschen?', en: 'Delete role “{name}”?' },
    tplDeleteError: { de: 'Die Rolle konnte nicht gelöscht werden.', en: 'The role could not be deleted.' },
    tplSaveError: { de: 'Die Rolle konnte nicht gespeichert werden.', en: 'The role could not be saved.' },
    tplLoadError: { de: 'Die Rollen konnten nicht geladen werden.', en: 'The roles could not be loaded.' },
    tplAdd: { de: 'Rolle hinzufügen', en: 'Add role' },
    tplNew: { de: 'Neue Rolle', en: 'New role' },
    tplEdit: { de: 'Rolle bearbeiten', en: 'Edit role' },
    tplColor: { de: 'Farbe', en: 'Colour' },
    tplColorHelp: { de: 'Die Farbe der Rollenkarte.', en: 'The colour of the role card.' },
    colorFieldCustom: { de: 'Eigene Farbe…', en: 'Custom colour…' },
    colorFieldPresets: { de: 'Systemfarben', en: 'System colours' },
    tplAutoTranslate: { de: 'Die englische Fassung übersetzt das System nach dem Speichern automatisch.', en: 'The system translates the German version automatically after saving.' },
    tplStartTitle: { de: 'Wie ein Chat in der Rolle beginnt', en: 'How a chat in the role starts' },
    tplStartSub: { de: 'Gilt in jedem Thema, das für die Rolle keinen eigenen Start einrichtet.', en: 'Applies in every topic that sets up no start of its own for the role.' },
    tplPromptHint: { de: 'Wer der Assistent in dieser Rolle ist und wie er antwortet. Regeln und feste Anweisungen hängt jedes Thema selbst an.', en: 'Who the assistant is in this role and how it answers. Each topic adds its own rules and the fixed instructions.' },
    adminTabRoles: { de: 'Rollen & Rechte', en: 'Roles & rights' },

    // Admin Nav Groups
    adminNavGroupConfig: { de: 'Konfiguration', en: 'Configuration' },
    adminNavGroupKbs: { de: 'Themen', en: 'Topics' },
    adminNavGroupUsers: { de: 'Nutzer', en: 'Users' },
    adminNavGroupMonitoring: { de: 'Monitoring', en: 'Monitoring' },

    // Admin → Rollen & Rechte (read-only overview; model in utils/systemRoleRights.ts)
    arNotice: { de: 'Rollen und Rechte sind fest im Code definiert. Bearbeitbare Rollen sind geplant.', en: 'Roles and rights are defined in code. Editable roles are planned.' },
    arRoleCount: { de: '{n} Rollen', en: '{n} roles' },
    arUserCountOne: { de: '{n} Benutzer', en: '{n} user' },
    arUserCountOther: { de: '{n} Benutzer', en: '{n} users' },
    arRoutes: { de: 'Routen', en: 'Routes' },
    arSystemRolesTitle: { de: 'Systemrollen', en: 'System roles' },
    arSystemRolesHint: { de: 'Gelten in der ganzen Anwendung. Vergeben werden sie unter Benutzer.', en: 'Apply across the whole application. They are assigned under Users.' },
    arKbRolesTitle: { de: 'Rollen in Themen', en: 'Roles in topics' },
    arKbRolesHint: { de: 'Gelten je Thema. Vergeben werden sie in den Mitgliedern des Themas.', en: 'Apply per topic. They are assigned in the topic’s members.' },
    arGroupUsers: { de: 'Benutzer', en: 'Users' },
    arGroupTopics: { de: 'Themen', en: 'Topics' },
    arGroupSystem: { de: 'System', en: 'System' },
    arRightManageUsers: { de: 'Benutzer verwalten', en: 'Manage users' },
    arRightManageUsersHint: { de: 'Benutzerliste ansehen und Rollen ändern. Admins vergeben nur Nutzer und API-Nutzer und ändern keine Admins oder Superadmins.', en: 'View the user list and change roles. Admins grant only user and API user and cannot change admins or superadmins.' },
    arRightAppointAdmins: { de: 'Admins ernennen', en: 'Appoint admins' },
    arRightAppointAdminsHint: { de: 'Die Rolle Admin vergeben oder entziehen. Superadmin kann niemand über die Oberfläche vergeben.', en: 'Grant or revoke the admin role. Nobody can grant superadmin through the interface.' },
    arRightDeleteUsers: { de: 'Benutzer löschen', en: 'Delete users' },
    arRightDeleteUsersHint: { de: 'Ein Benutzerkonto endgültig löschen.', en: 'Delete a user account permanently.' },
    arRightCreatePrivateTopic: { de: 'Thema anlegen (privat)', en: 'Create a topic (private)' },
    arRightCreatePrivateTopicHint: { de: 'Ein eigenes, privates Thema anlegen.', en: 'Create an own, private topic.' },
    arRightManageGlobalTopics: { de: 'Globale Themen verwalten', en: 'Manage global topics' },
    arRightManageGlobalTopicsHint: { de: 'Globale Themen anlegen, veröffentlichen und zurückziehen, Kategorien pflegen.', en: 'Create, publish and unpublish global topics, maintain categories.' },
    arRightAdvancedTopicSettings: { de: 'Thema-Einstellungen (erweitert)', en: 'Topic settings (advanced)' },
    arRightAdvancedTopicSettingsHint: { de: 'RAG-Einstellungen, Evals und Workflow eines Themas. Setzt zusätzlich die Themenrolle Admin voraus.', en: 'RAG settings, evals and workflow of a topic. Also requires the admin role in that topic.' },
    arRightManageAnyTopic: { de: 'Jedes Thema löschen oder übertragen', en: 'Delete or transfer any topic' },
    arRightManageAnyTopicHint: { de: 'Ein beliebiges Thema löschen oder einem anderen Besitzer übertragen (Themen-Übersicht).', en: 'Delete any topic or transfer it to another owner (topic overview).' },
    arRightApiAccess: { de: 'API-Zugriff', en: 'API access' },
    arRightApiAccessHint: { de: 'API-Schlüssel erstellen und verwalten.', en: 'Create and manage API keys.' },
    arRightAiModels: { de: 'KI-Modelle', en: 'AI models' },
    arRightAiModelsHint: { de: 'KI-Anbieter und Modelle konfigurieren.', en: 'Configure AI providers and models.' },
    arRightAuthProviders: { de: 'Login-Anbieter', en: 'Login providers' },
    arRightAuthProvidersHint: { de: 'Die Anmeldung (LDAP, OIDC) konfigurieren. Ein Login-Anbieter bestätigt Benutzernamen, darum nur Superadmins.', en: 'Configure the login (LDAP, OIDC). A login provider vouches for usernames, so superadmins only.' },
    arRightMonitoring: { de: 'Monitoring', en: 'Monitoring' },
    arRightMonitoringHint: { de: 'Themen-Übersicht, System Health und Metriken ansehen.', en: 'View the topic overview, system health and metrics.' },
    arRightSystemSettings: { de: 'Systemeinstellungen', en: 'System settings' },
    arRightSystemSettingsHint: { de: 'Einstellungen, Suchanbieter, Agenten und Neu-Einbettung.', en: 'Settings, search providers, agents and re-embedding.' },
    arRightAuditLogs: { de: 'Audit-Logs', en: 'Audit logs' },
    arRightAuditLogsHint: { de: 'Das Protokoll der Admin-Aktionen lesen.', en: 'Read the log of admin actions.' },
    arScopeUpToApiUser: { de: 'bis API-Nutzer', en: 'up to API user' },
    arScopeAsTopicAdmin: { de: 'als Thema-Admin', en: 'as topic admin' },
    arRoleSuperadminTipLead: { de: 'Betreibt die Installation.', en: 'Operates the installation.' },
    arTipPassesEveryCheck: { de: 'Besteht jede Rollenprüfung', en: 'Passes every role check' },
    arTipOwnerEverywhere: { de: 'Ist Besitzer jedes Themas', en: 'Is owner of every topic' },
    arTipNotAssignable: { de: 'Kann über die Oberfläche nicht vergeben werden', en: 'Cannot be granted through the interface' },
    arRoleAdminTipLead: { de: 'Verwaltet Benutzer, globale Themen und KI-Modelle.', en: 'Manages users, global topics and AI models.' },
    arTipAdminAssigns: { de: 'Vergibt nur Nutzer und API-Nutzer', en: 'Grants only user and API user' },
    arTipAdminNoAdmins: { de: 'Ändert keine anderen Admins', en: 'Cannot change other admins' },
    arTipAdminGlobalTopics: { de: 'Ist Admin jedes globalen Themas', en: 'Is admin of every global topic' },
    arRoleApiUserTipLead: { de: 'Nutzer mit Zugriff auf die API.', en: 'A user with access to the API.' },
    arTipApiKeys: { de: 'Erstellt API-Schlüssel', en: 'Creates API keys' },
    arTipAdvancedAsTopicAdmin: { de: 'Erweiterte Thema-Einstellungen, wo er Thema-Admin ist', en: 'Advanced topic settings where they are topic admin' },
    arRoleUserTipLead: { de: 'Die Standardrolle jedes neuen Kontos.', en: 'The default role of every new account.' },
    arTipPrivateTopics: { de: 'Legt private Themen an', en: 'Creates private topics' },
    arTipTopicRole: { de: 'Darf in Themen, was seine Themenrolle erlaubt', en: 'May do in topics what their topic role allows' },
    arPerTopic: { de: 'pro Thema', en: 'per topic' },
    arPerTopicHint: { de: 'Pro Thema einstellbar in Thema-Einstellungen → Berechtigungen. Standard: {default}.', en: 'Set per topic in Topic settings → Permissions. Default: {default}.' },
    arDefaultOn: { de: 'an', en: 'on' },
    arDefaultOff: { de: 'aus', en: 'off' },
    arKbFlagsNotice: { de: 'Was Bearbeiter und Leser mit Quellen dürfen, ist pro Thema einstellbar in Thema-Einstellungen → Berechtigungen.', en: 'What editors and viewers may do with sources is set per topic in Topic settings → Permissions.' },
    arMappingTitle: { de: 'Systemrollen in Themen', en: 'System roles in topics' },
    arMapSuperadmin: { de: 'in jedem Thema Besitzer.', en: 'owner in every topic.' },
    arMapAdmin: { de: 'in jedem globalen Thema Admin, außer eine eigene Mitgliedschaft im Thema legt etwas anderes fest.', en: 'admin in every global topic, unless an own membership in the topic says otherwise.' },
    arMapOthersLabel: { de: 'Alle anderen', en: 'Everyone else' },
    arMapOthers: { de: 'die Rolle aus der Mitgliederliste des Themas; in veröffentlichten globalen Themen sonst Leser.', en: 'the role from the topic’s member list; in published global topics otherwise viewer.' },

    // KB Overview controls
    kbSearchPlaceholder: { de: 'Themen suchen…', en: 'Search topics…' },
    columnsToggle: { de: 'Spalten', en: 'Columns' },
    colLastActivity: { de: 'Letzte Aktivität', en: 'Last activity' },
    colActivity: { de: 'Aktivität', en: 'Activity' },
    refresh: { de: 'Aktualisieren', en: 'Refresh' },
    kbAutoRefresh: { de: 'Auto-Aktualisierung (10s)', en: 'Auto-refresh (10s)' },
    kbOverviewLoadError: { de: 'Fehler beim Laden der Themen-Übersicht', en: 'Error loading topic overview' },
    kbNoKnowledgeBases: { de: 'Keine Themen.', en: 'No topics.' },
    colName: { de: 'Name', en: 'Name' },
    colOwner: { de: 'Besitzer', en: 'Owner' },
    colSize: { de: 'Größe', en: 'Size' },
    colFailed: { de: 'Fehler', en: 'Failed' },
    kbActionPublishLive: { de: 'Veröffentlichen', en: 'Publish' },
    kbStagedBadge: { de: 'Nicht live', en: 'Not live' },
    kbStagedHint: { de: 'Öffentlich, aber noch nicht freigeschaltet: sichtbar nur für Thema-Admins und Systemadmins.', en: 'Public, but not live yet: visible only to topic admins and system admins.' },
    globalKbCardIncompleteNotice: { de: '{n} von {total} globalen Themen zeigen in „Entdecken“ eine unvollständige Karte. Die fehlenden Angaben stehen am jeweiligen Thema: Kategorie im ⋮-Menü, Beschreibung in den Thema-Einstellungen unter Startseite, Dokumente und Stand nach dem ersten erfolgreich verarbeiteten Dokument.', en: '{n} of {total} global topics show an incomplete card in Discover. The missing fields are listed at each topic: category in the ⋮ menu, description in the topic settings under Start page, documents and date after the first successfully processed document.' },
    globalKbCardMissing: { de: 'Fehlt: {fields}', en: 'Missing: {fields}' },
    globalKbMissingCategory: { de: 'Kategorie', en: 'Category' },
    globalKbMissingDescription: { de: 'eigene Beschreibung (es steht der Standardtext)', en: 'own description (the default text shows)' },
    globalKbMissingDocuments: { de: 'Dokumente', en: 'Documents' },
    globalKbMissingAsOf: { de: 'Stand', en: 'Date' },
    colProcessing: { de: 'In Bearbeitung', en: 'Processing' },
    colChats: { de: 'Chats', en: 'Chats' },
    colCreated: { de: 'Erstellt', en: 'Created' },
    colOldestContent: { de: 'Ältester Inhalt', en: 'Oldest content' },
    colStaleShare: { de: 'Veraltet', en: 'Stale' },
    colLastSync: { de: 'Letzte Synchronisierung', en: 'Last sync' },
    colRagas: { de: 'RAGAS (24 Std.)', en: 'RAGAS (24h)' },
    colRagasTooltip: {
        de: 'RAGAS-Stichprobe der letzten 24 Stunden: Anzahl · F = Treue (Faithfulness), AR = Antwortrelevanz (Answer Relevance), CP = Kontextpräzision (Context Precision). Ein Bindestrich statt Wert bedeutet: kein Ergebnis für diese Metrik (Judge-Aufruf fehlgeschlagen).',
        en: 'RAGAS sample over the trailing 24 hours: count · F = Faithfulness, AR = Answer Relevance, CP = Context Precision. A dash instead of a value means no result for that metric (the judge call failed).',
    },
    kbSyncFailing: { de: 'Synchronisierung fehlerhaft', en: 'Sync failing' },
    // Per-kind sync status (Wave-4 Task 7 / W4-R9): a KB with several source
    // kinds shows the worst one in the lastSync cell and lists all of them
    // in its tooltip, so one healthy RSS feed cannot mask a git/Confluence
    // source that has never synced.
    syncNeverSucceeded: { de: 'Noch nie erfolgreich synchronisiert', en: 'Never succeeded' },
    syncKindLabel_rss: { de: 'RSS', en: 'RSS' },
    syncKindLabel_confluence: { de: 'Confluence', en: 'Confluence' },
    syncKindLabel_git: { de: 'Git-Repository', en: 'Git repository' },
    // KB Overview — superadmin actions
    colActions: { de: 'Aktionen', en: 'Actions' },
    kbActionDelete: { de: 'Thema löschen', en: 'Delete topic' },
    kbActionTransfer: { de: 'Besitzer ändern', en: 'Change owner' },
    kbDeleteTitle: { de: 'Thema löschen', en: 'Delete topic' },
    kbDeleteWarning: {
        de: 'Diese Aktion ist endgültig. Alle Quellen, Chunks, Chats und Speicherobjekte dieses Themas werden unwiderruflich gelöscht.',
        en: 'This action is permanent. Every source, chunk, chat, and storage object of this topic is deleted irreversibly.',
    },
    kbDeleteGlobalNote: {
        de: 'Dies ist ein globales Thema — es ist für alle Nutzenden sichtbar.',
        en: 'This is a global topic — it is visible to every user.',
    },
    kbDeleteStats: { de: '{files} Quellen · {size} · {chats} Chats', en: '{files} sources · {size} · {chats} chats' },
    kbDeleteConfirmLabel: {
        de: 'Tippe zur Bestätigung den Namen des Themas ein:',
        en: 'Type the topic name to confirm:',
    },
    kbDeleteFailed: { de: 'Löschen fehlgeschlagen', en: 'Delete failed' },
    kbTransferTitle: { de: 'Besitzer ändern', en: 'Change owner' },
    kbTransferIntro: {
        de: 'Der bisherige Besitzer behält Bearbeitungsrechte in diesem Thema.',
        en: 'The previous owner keeps edit access to this topic.',
    },
    kbTransferCurrentOwner: { de: 'Aktueller Besitzer', en: 'Current owner' },
    kbTransferNoOwner: { de: 'Kein Besitzer', en: 'No owner' },
    kbTransferSearchPlaceholder: { de: 'Nutzende suchen…', en: 'Search users…' },
    kbTransferNoUsers: { de: 'Keine passenden Nutzenden.', en: 'No matching users.' },
    kbTransferSubmit: { de: 'Besitzer übertragen', en: 'Transfer ownership' },
    kbTransferFailed: { de: 'Übertragung fehlgeschlagen', en: 'Transfer failed' },
    kbTransferUsersLoadError: { de: 'Fehler beim Laden der Nutzenden', en: 'Error loading users' },
    // KB Overview — publish (POST /api/admin/kb/{id}/publish). Only offered
    // for private KBs; the reverse direction lives in the global-KB admin tab.
    kbActionPublish: { de: 'Öffentlich machen', en: 'Make public' },
    kbPublishTitle: { de: 'Thema öffentlich machen', en: 'Make topic public' },
    kbPublishWarning: {
        de: 'Sobald es veröffentlicht ist, kann JEDE angemeldete Person dieses Thema lesen.',
        en: 'Once it is published, EVERY authenticated user will be able to read this topic.',
    },
    kbPublishStagedNote: {
        de: 'Es geht dabei noch nicht live: bis du es im Tab „Globale Themen" veröffentlichst, sehen es nur Thema-Admins und Systemadmins.',
        en: 'It does not go live yet: until you publish it in the “Global Topics” tab, only topic admins and system admins can see it.',
    },
    kbPublishOwnerNote: {
        de: 'Öffentliche Themen haben keinen Besitzer — der bisherige Besitzer behält als Thema-Admin vollen Zugriff.',
        en: 'Public topics have no owner — the previous owner keeps full access as a topic admin.',
    },
    kbPublishFailed: { de: 'Veröffentlichen fehlgeschlagen', en: 'Publishing failed' },
    queueWaiting: { de: 'Wartend', en: 'Waiting' },
    queueActive: { de: 'Aktiv', en: 'Active' },
    queueFailed: { de: 'Fehlgeschlagen', en: 'Failed' },
    published: { de: 'Veröffentlicht', en: 'Published' },
    unpublished: { de: 'Nicht veröffentlicht', en: 'Unpublished' },
    // Home KB-card information scent (improvement #6)
    kbLastActive: { de: 'Zuletzt aktiv', en: 'Last active' },
    kbFilesChip: { de: '{n} Quellen', en: '{n} sources' },
    kbMessagesChip: { de: '{n} Nachrichten', en: '{n} messages' },
    kbFailedChip: { de: '{n} fehlgeschlagen', en: '{n} failed' },
    kbProcessingChip: { de: '{n} in Bearbeitung', en: '{n} processing' },
    // The card's meta lines (KI-848): label muted, relative value bold.
    kbCardUsed: { de: 'Genutzt', en: 'Used' },
    kbListColTopic: { de: 'Thema', en: 'Topic' },
    kbListColSources: { de: 'Quellen', en: 'Sources' },
    kbListColChats: { de: 'Chats', en: 'Chats' },
    kbListColLastActive: { de: 'Zuletzt aktiv', en: 'Last active' },
    kbListColSharing: { de: 'Freigabe', en: 'Sharing' },
    kbListColAsOf: { de: 'Stand', en: 'As of' },
    kbCardUpdated: { de: 'Aktualisiert', en: 'Updated' },
    // Dragging the topic cards into the user's own order.
    kbMoveCard: { de: 'Verschieben', en: 'Move' },
    kbGroupFavorites: { de: 'Favoriten', en: 'Favorites' },
    kbGroupOthers: { de: 'Weitere Themen', en: 'Other topics' },
    kbDragInstructions: { de: 'Leertaste nimmt das Thema auf. Pfeiltasten verschieben es, Leertaste legt es ab, Escape bricht ab.', en: 'Press space to pick up the topic. Use the arrow keys to move it, space to drop it, escape to cancel.' },
    kbDragStart: { de: '{name} aufgenommen.', en: 'Picked up {name}.' },
    kbDragOver: { de: '{name} ist bei Position {n} von {total}.', en: '{name} is at position {n} of {total}.' },
    kbDragEnd: { de: '{name} an Position {n} von {total} abgelegt.', en: 'Dropped {name} at position {n} of {total}.' },
    kbDragCancel: { de: 'Verschieben von {name} abgebrochen.', en: 'Moving {name} cancelled.' },
    kbDragOverGroup: { de: '{name} ist über „{group}".', en: '{name} is over "{group}".' },
    kbDragEndGroup: { de: '{name} in „{group}" abgelegt.', en: 'Dropped {name} in "{group}".' },
    kbDropToFavorite: { de: 'Hierher ziehen, um es zu den Favoriten hinzuzufügen', en: 'Drop here to add it to your favorites' },
    kbDropToUnfavorite: { de: 'Hierher ziehen, um es aus den Favoriten zu nehmen', en: 'Drop here to remove it from your favorites' },

    // AI Configs Tab
    aiConfigurations: { de: 'KI-Konfigurationen', en: 'AI Configurations' },
    noConfigsFound: { de: 'Keine Konfigurationen gefunden.', en: 'No configurations found.' },
    newConfig: { de: 'Neue Konfiguration', en: 'New Configuration' },
    editConfig2: { de: 'Konfiguration bearbeiten', en: 'Edit Configuration' },
    configName: { de: 'Konfigurationsname', en: 'Configuration Name' },
    configNamePlaceholder: { de: 'z.B. Produktion OpenAI', en: 'e.g. Production OpenAI' },
    provider: { de: 'Anbieter', en: 'Provider' },
    apiKey: { de: 'API-Schlüssel', en: 'API Key' },
    baseUrl: { de: 'Base URL', en: 'Base URL' },
    chatModels: { de: 'Chat-Modelle', en: 'Chat Models' },
    embeddingModels: { de: 'Embedding-Modelle', en: 'Embedding Models' },
    rerankModels: { de: 'Rerank-Modelle', en: 'Rerank Models' },
    ttsModels: { de: 'TTS-Modelle', en: 'TTS Models' },
    sttModels: { de: 'STT-Modelle (Speech-to-Text)', en: 'STT Models (Speech-to-Text)' },
    reasoning: { de: 'Gedankengang (Reasoning)', en: 'Reasoning' },
    addModel: { de: 'Modell hinzufügen', en: 'Add Model' },
    saveConfig: { de: 'Konfiguration speichern', en: 'Save Configuration' },
    addConfig: { de: 'Konf. hinzufügen', en: 'Add Config' },
    addProvider: { de: 'Anbieter hinzufügen', en: 'Add Provider' },
    configNameRequired: { de: 'Konfigurationsname ist erforderlich', en: 'Configuration name is required' },
    apiKeyRequired: { de: 'API-Schlüssel ist erforderlich', en: 'API key is required' },
    providerNameRequired: { de: 'Anbietername ist erforderlich', en: 'Provider name is required' },
    ldapUrlRequired: { de: 'LDAP URL ist erforderlich', en: 'LDAP URL is required' },
    searchBaseRequired: { de: 'Suchbasis ist erforderlich', en: 'Search base is required' },
    // active already defined in RSS Feeds section
    add: { de: 'Hinzufügen', en: 'Add' },
    connectionTesting: { de: 'Verbindung wird getestet...', en: 'Testing connection...' },
    connectionSuccess: { de: 'Verbindung erfolgreich', en: 'Connection successful' },
    connectionFailed: { de: 'Verbindung fehlgeschlagen', en: 'Connection failed' },

    // Models per job (per-task model overrides moved from Agent tab)
    modelsPerJob: { de: 'Modelle pro Aufgabe', en: 'Models per job' },
    modelsPerJobDesc: {
        de: 'Optionale Modell-Overrides für einzelne Hintergrund-Jobs. Leer = Standard-Chat-Modell des Themas (bzw. der globale Fast-Tier-Default, falls gesetzt).',
        en: 'Optional model overrides for individual background jobs. Empty = use the topic’s default chat model (or the global fast-tier default if set).',
    },
    modelTierFast: { de: 'Globaler Fast-Tier-Default', en: 'Global fast-tier default' },
    modelTierFastHelp: {
        de: 'Deployment-weiter Default für alle Fast-Tier-Aufgaben (CRAG-Grader, KG-Extraktor, kontextuelle Anreicherung, Self-RAG-Verifier, DAG-Critic, Longmem-Extraktor, Themen-Router, RAPTOR-Summariser). Per-Job-Overrides oben haben Vorrang. Leer = jede Aufgabe fällt auf das Chat-Modell des Themas zurück.',
        en: 'Deployment-wide default for every fast-tier task (CRAG grader, KG extractor, contextual enricher, Self-RAG verifier, DAG critic, longmem extractor, topic router, RAPTOR summariser). Per-job overrides above win. Empty = each task falls back to the topic’s chat model.',
    },

    // Auth Tab
    authProviders: { de: 'Authentifizierungsanbieter', en: 'Authentication Providers' },
    noProvidersFound: { de: 'Keine Authentifizierungsanbieter gefunden.', en: 'No authentication providers found.' },
    newAuthProvider: { de: 'Neuer Auth-Anbieter', en: 'New Auth Provider' },
    editAuthProvider: { de: 'Auth-Anbieter bearbeiten', en: 'Edit Auth Provider' },
    providerName: { de: 'Anbietername', en: 'Provider Name' },
    providerNamePlaceholder: { de: 'z.B. Universität LDAP', en: 'e.g. University LDAP' },
    providerType: { de: 'Typ', en: 'Type' },
    ldapUrl: { de: 'LDAP URL', en: 'LDAP URL' },
    bindDn: { de: 'Bind-DN', en: 'Bind DN' },
    bindCredentials: { de: 'Bind-Anmeldedaten', en: 'Bind Credentials' },
    searchBaseDn: { de: 'Suchbasis (Search Base)', en: 'Search Base' },
    ldapUniqueIdAttribute: { de: 'ID-Attribut (optional)', en: 'ID attribute (optional)' },
    errorLdapIdAttributeInUse: {
        de: 'Das ID-Attribut lässt sich nicht ändern, solange Konten daran gebunden sind. Löse die Bindungen zuerst (siehe Betriebsdokumentation).',
        en: 'The ID attribute cannot change while accounts are bound to it. Clear those bindings first (see the operations docs).',
    },
    ldapUniqueIdAttributeInvalid: { de: 'Nur ein Attributname wie entryUUID, ohne Leerzeichen', en: 'Only an attribute name such as entryUUID, without spaces' },
    ldapUniqueIdAttributeHelp: {
        de: 'Attribut, das eine Person dauerhaft kennzeichnet, egal unter welchem Namen sie sich anmeldet. Leer lassen für entryUUID oder objectGUID. Ein eigenes Attribut muss eindeutig, unveränderlich und einwertig sein und von der Verwaltung gepflegt werden; wer es nicht hat, kann sich nicht anmelden. Nach den ersten Anmeldungen nicht mehr ändern.',
        en: 'Attribute that identifies a person for good, whichever name they sign in with. Leave blank for entryUUID or objectGUID. A custom attribute must be unique, unchangeable, single-valued and maintained by the administrators; people without it cannot sign in. Do not change it once people have signed in.',
    },
    saveProvider: { de: 'Anbieter speichern', en: 'Save Provider' },
    enabled: { de: 'Aktiviert', en: 'Enabled' },
    // OIDC
    oidcIssuerUrl: { de: 'Issuer-URL', en: 'Issuer URL' },
    oidcIssuerUrlPlaceholder: { de: 'https://idp.example.com', en: 'https://idp.example.com' },
    oidcClientId: { de: 'Client-ID', en: 'Client ID' },
    oidcClientSecret: { de: 'Client-Secret', en: 'Client Secret' },
    oidcClientSecretHelp: { de: 'Wird verschlüsselt gespeichert. Leer lassen, um den vorhandenen Wert beizubehalten.', en: 'Stored encrypted. Leave blank to keep the existing value.' },
    oidcScopes: { de: 'Scopes (kommagetrennt)', en: 'Scopes (comma-separated)' },
    oidcScopesPlaceholder: { de: 'openid, email, profile', en: 'openid, email, profile' },
    oidcRedirectUri: { de: 'Redirect-URI', en: 'Redirect URI' },
    oidcRedirectUriHelp: { de: 'Muss bei Ihrem IdP als zulässige Redirect-URI eingetragen sein.', en: 'Must be registered as an allowed redirect URI with your IdP.' },
    oidcSuccessRedirect: { de: 'Erfolgs-Weiterleitung (optional)', en: 'Success redirect (optional)' },
    oidcSuccessRedirectHelp: { de: 'Pfad, auf den der Nutzer nach erfolgreichem Login weitergeleitet wird. Standard: /', en: 'Path the user is redirected to after a successful login. Defaults to /.' },
    oidcPostLogoutRedirect: { de: 'Post-Logout-Weiterleitung (optional)', en: 'Post-logout redirect (optional)' },
    oidcPostLogoutRedirectHelp: { de: 'Wird beim RP-initiierten Logout als post_logout_redirect_uri an den IdP übergeben. Muss beim IdP registriert sein. Standard: erfolgreicher Login-Pfad bzw. /.', en: 'Forwarded to the IdP as post_logout_redirect_uri during RP-initiated logout. Must be pre-registered with the IdP. Defaults to the success-redirect path, then /.' },
    oidcIssuerUrlRequired: { de: 'Issuer-URL ist erforderlich', en: 'Issuer URL is required' },
    oidcClientIdRequired: { de: 'Client-ID ist erforderlich', en: 'Client ID is required' },
    oidcRedirectUriRequired: { de: 'Redirect-URI ist erforderlich', en: 'Redirect URI is required' },
    loginWithSso: { de: 'Mit {institution}-Account anmelden', en: 'Sign in with {institution} account' },
    oidcLoginFailed: { de: 'Anmeldung über Single Sign-On fehlgeschlagen', en: 'Single Sign-On login failed' },
    oidcLoginExpired: { de: 'Die Anmeldung ist abgelaufen. Bitte melde dich erneut an.', en: 'The sign-in has expired. Please sign in again.' },
    oidcLoginUnavailable: { de: 'Single Sign-On ist gerade nicht erreichbar. Bitte versuche es später erneut.', en: 'Single Sign-On is currently unavailable. Please try again later.' },
    oidcLoginNoEmail: { de: 'Für dein Konto ist keine bestätigte E-Mail-Adresse hinterlegt. Wende dich an den Support.', en: 'Your account has no verified e-mail address. Please contact support.' },

    // Users Tab
    userManagement: { de: 'Benutzerverwaltung', en: 'User Management' },
    noUsersFound: { de: 'Keine Benutzer gefunden.', en: 'No users found.' },
    adminUsersSearch: { de: 'Benutzer suchen', en: 'Search users' },
    userInfo: { de: 'Benutzerinfo', en: 'User info' },
    userInfoId: { de: 'Benutzer-ID', en: 'User ID' },
    userInfoMemberSince: { de: 'Mitglied seit', en: 'Member since' },
    adminUsersFilterRole: { de: 'Rolle', en: 'Role' },
    adminUsersAllRoles: { de: 'Alle Rollen', en: 'All roles' },
    adminUsersNoMatch: { de: 'Kein Benutzer entspricht der Suche.', en: 'No user matches the search.' },
    paginationRange: { de: '{from}–{to} von {total}', en: '{from}–{to} of {total}' },

    // Search Tab
    searchProviderConfig: { de: 'Suchanbieter-Konfiguration', en: 'Search Provider Configuration' },
    webSearchSection: { de: 'Web-Suche', en: 'Web Search' },
    webSearchEnabled: { de: 'Web-Suche aktivieren', en: 'Enable Web Search' },
    googleSearchApiKey: { de: 'Google Search API-Schlüssel', en: 'Google Search API Key' },
    googleSearchApiKeyHelp: { de: 'Erforderlich für das Websearch-Tool (Custom Search JSON API).', en: 'Required for the web search tool (Custom Search JSON API).' },
    googleSearchCx: { de: 'Google Search Engine ID (CX)', en: 'Google Search Engine ID (CX)' },
    googleSearchCxHelp: { de: 'Die ID deiner benutzerdefinierten Suchmaschine aus der Programmable Search Engine Konsole.', en: 'The ID of your custom search engine from the Programmable Search Engine Console.' },
    saveSearchProviders: { de: 'Suchanbieter speichern', en: 'Save Search Providers' },

    // Agent Tab
    agentConfig: { de: 'Agent-Konfiguration', en: 'Agent Configuration' },
    agentConfigDesc: { de: 'Konfigurieren Sie hier die Einstellungen für KI-Agenten wie Präsentationserstellung, Zusammenfassungen, etc.', en: 'Configure settings for AI agents such as presentation creation, summaries, etc.' },
    ragQuality: { de: 'RAG-Qualität', en: 'RAG Quality' },
    agentSectionGeneral: { de: 'Retrieval-Defaults', en: 'Retrieval defaults' },
    agentSectionHybridSearch: { de: 'Hybride Suche', en: 'Hybrid Search' },
    agentSectionReranker: { de: 'Reranker', en: 'Reranker' },
    agentSectionPerRouteTopN: { de: 'Top-N pro Routentyp', en: 'Per-route Top-N' },
    agentSectionQueryEnhancement: { de: 'Anfrageverbesserung', en: 'Query Enhancement' },
    agentSectionCragAdaptive: { de: 'CRAG & Adaptives Routing', en: 'CRAG & Adaptive Routing' },
    agentSectionGraph: { de: 'Wissensgraph (GraphRAG)', en: 'Knowledge Graph (GraphRAG)' },
    agentSectionMultiStep: { de: 'Mehrschritt-Pipelines', en: 'Multi-step Pipelines' },
    agentSectionConversation: { de: 'Konversation & Folgefragen', en: 'Conversation & follow-ups' },
    agentSectionAttachments: { de: 'Anhänge im Chat', en: 'Chat attachments' },
    chatAttachmentsContextShare: { de: 'Anteil am Kontextfenster', en: 'Share of the context window' },
    chatAttachmentsContextShareHelp: {
        de: 'Wie viel des Kontextfensters des Antwortmodells angehängte Dokumente zusammen füllen dürfen (0,1–0,9). Der Rest bleibt für Systemprompt, Quellen des Themas, Verlauf und Antwort.',
        en: 'How much of the answer model’s context window attached documents may fill together (0.1–0.9). The rest is left for the system prompt, the topic’s sources, history and the answer.',
    },
    chatAttachmentsFallbackContextWindow: { de: 'Kontextfenster ohne Angabe (Tokens)', en: 'Context window when unset (tokens)' },
    chatAttachmentsFallbackContextWindowHelp: {
        de: 'Gilt für Antwortmodelle, für die beim KI-Anbieter kein Kontextfenster eingetragen ist. Bewusst niedrig, damit ein Modell nie überfüllt wird.',
        en: 'Used for answer models without a context window in the AI provider settings. Deliberately low, so a model is never overfilled.',
    },
    chatAttachmentsMaxPerMessage: { de: 'Max. Anhänge pro Nachricht', en: 'Max attachments per message' },
    chatAttachmentsMaxPerMessageHelp: {
        de: 'Wie viele Dateien eine Chatnachricht höchstens mitbringen darf (1–50).',
        en: 'The most files one chat message may carry (1–50).',
    },
    chatAttachmentsMaxFileMb: { de: 'Max. Dateigröße pro Anhang (MB)', en: 'Max file size per attachment (MB)' },
    chatAttachmentsMaxFileMbHelp: {
        de: 'Größte Datei, die im Chat angehängt werden kann (1–500 MB, Standard 50). Ob ihr Text passt, entscheidet danach der Anteil am Kontextfenster; die Größe begrenzt nur, wie lange Hochladen und Lesen dauern.',
        en: 'Largest file that can be attached in the chat (1–500 MB, default 50). Whether its text fits is then decided by the context-window share; the size only bounds how long upload and reading take.',
    },
    chatAnswerHistoryEnabled: { de: 'Chat-Verlauf an Antwort-LLM', en: 'Conversation history to answer LLM' },
    chatAnswerHistoryEnabledHelp: {
        de: 'Übergibt die letzten Gesprächsrunden an das Antwort-Modell, damit Folgefragen wie „kannst du das als Tabelle erstellen?" sich auf die vorherige Antwort beziehen können. Standard: an (Korrektheits-Fix, kein Opt-in-Feature).',
        en: 'Passes the recent conversation turns to the answer model so follow-ups like "can you show this as a table?" can refer to the previous answer. Default: on (correctness fix, not an opt-in feature).',
    },
    chatAnswerHistoryMessages: { de: 'Verlauf: max. Nachrichten', en: 'History: max messages' },
    chatAnswerHistoryMessagesHelp: {
        de: 'Wie viele der letzten Nachrichten mitgegeben werden (Standard 6 = 3 Runden).',
        en: 'How many recent messages are passed along (default 6 = 3 turns).',
    },
    chatAnswerHistoryMaxChars: { de: 'Verlauf: max. Zeichen pro Nachricht', en: 'History: max chars per message' },
    chatAnswerHistoryMaxCharsHelp: {
        de: 'Kürzt jede Verlaufs-Nachricht auf diese Zeichenzahl, um die Token-Kosten zu begrenzen (Standard 4000).',
        en: 'Truncates each history message to this many characters to bound token cost (default 4000).',
    },
    chatTransformFollowupEnabled: { de: 'Umform-Folgefragen ohne Retrieval', en: 'Transform follow-ups without retrieval' },
    chatTransformFollowupEnabledHelp: {
        de: 'Folgefragen wie „das als Tabelle / fasse das zusammen / übersetze das" formen die vorherige Antwort um, statt den Korpus neu zu durchsuchen (eine neue Suche würde den Umfang neu definieren — z. B. ALLE Veranstaltungen statt der gerade gezeigten). Quellen der vorherigen Antwort werden übernommen. Standard: an.',
        en: 'Follow-ups like "show that as a table / summarize that / translate that" reformat the previous answer instead of re-searching the corpus (a fresh search would redefine the scope — e.g. ALL events instead of the ones just shown). The previous answer\'s sources are carried over. Default: on.',
    },
    agentSectionCorpusTable: { de: 'Korpus-Vergleichstabellen', en: 'Corpus comparison tables' },
    agentSectionValidation: { de: 'Validierung & QA', en: 'Validation & QA' },
    agentSectionIngestion: { de: 'Ingestion & Parsing', en: 'Ingestion & Parsing' },
    agentSectionObservability: { de: 'Observability', en: 'Observability' },
    agentSectionTools: { de: 'Tools (MCP)', en: 'Tools (MCP)' },
    agentSectionTabular: { de: 'Tabellen / Tabellenkalkulation', en: 'Tabular / Spreadsheets' },
    agentFilterPlaceholder: { de: 'Einstellungen filtern…', en: 'Filter settings…' },
    agentExpandAll: { de: 'Alle ausklappen', en: 'Expand all' },
    agentCollapseAll: { de: 'Alle einklappen', en: 'Collapse all' },
    minSimilarityThreshold: { de: 'Minimaler Ähnlichkeitsschwellenwert', en: 'Minimum Similarity Threshold' },
    minSimilarityThresholdHelp: { de: 'Suchergebnisse mit einer Vektorähnlichkeit unter diesem Wert werden herausgefiltert (Standard: 0.3). Höhere Werte = strengere Filterung. Setzen Sie den Wert auf 0, um die Filterung zu deaktivieren.', en: 'Search results with vector similarity below this value are filtered out (default: 0.3). Higher values = stricter filtering. Set to 0 to disable.' },
    autoSpellCorrect: { de: 'Automatische Rechtschreibkorrektur', en: 'Automatic Spell Correction' },
    autoSpellCorrectHelp: { de: 'Suchanfragen werden vor der Suche automatisch auf Rechtschreibfehler korrigiert. Dies verbessert die Ergebnisse bei Tippfehlern (~100ms Latenz).', en: 'Search queries are automatically spell-checked before searching. Improves results for typos (~100ms latency).' },
    defaultTopK: { de: 'Standard Top-K', en: 'Default Top-K' },
    defaultTopKHelp: { de: 'Anzahl der Chunks, die bei der Suche standardmäßig abgerufen werden (Standard: 5). Höhere Werte liefern mehr Kontext.', en: 'Number of chunks retrieved by default during search (default: 5). Higher values provide more context.' },
    chatAnswerTemperature: { de: 'Antwort-Temperatur', en: 'Answer temperature' },
    chatAnswerTemperatureHelp: { de: 'Sampling-Temperatur für die Antwortgenerierung (Standard: 0.3, Bereich 0–2). Niedriger = deterministischer/sachlicher, höher = vielfältiger. top_p/top_k werden nicht hier gesetzt — sie kommen aus der generation_config des Modells (vLLM --generation-config auto). Gilt für gestreamte Chat-Antworten.', en: 'Sampling temperature for answer generation (default: 0.3, range 0–2). Lower = more deterministic/factual, higher = more diverse. top_p/top_k are not set here — they come from the model\'s generation_config via vLLM --generation-config auto. Applies to streamed chat answers.' },
    scoreDropThreshold: { de: 'Score-Drop-Schwellenwert', en: 'Score Drop Threshold' },
    scoreDropThresholdHelp: { de: 'Wenn der Score-Abfall zwischen aufeinanderfolgenden Ergebnissen diesen Anteil überschreitet, werden die restlichen abgeschnitten (Standard: 0.15). Setzen Sie 0 zum Deaktivieren.', en: 'When the score drop between consecutive results exceeds this fraction, remaining results are trimmed (default: 0.15). Set 0 to disable.' },
    mmrLambda: { de: 'MMR-Diversität (λ)', en: 'MMR diversity (λ)' },
    mmrLambdaHelp: {
        de: 'Balanciert Relevanz vs. Vielfalt im Suchergebnis. 1.0 = nur Relevanz (kein MMR), 0.5 = ausgewogen, 0.0 = maximale Vielfalt. Standard 0.7 für Frage-Antwort-Workloads.',
        en: 'Balances relevance vs. diversity in search results. 1.0 = pure relevance (no MMR), 0.5 = balanced, 0.0 = maximum diversity. Default 0.7 for Q&A workloads.',
    },
    rerankBlendAlpha: { de: 'Reranker-Gewicht (α)', en: 'Reranker weight (α)' },
    rerankBlendAlphaHelp: {
        de: 'Wie stark der Cross-Encoder-Reranker das finale Ranking dominiert. 1.0 = nur Reranker-Scores (Standard, beste Kalibrierung), 0.5 = klassische 50/50-Mischung mit RRF, 0.0 = Reranker wird ignoriert. Nur aktiv, wenn ein Reranker konfiguriert ist.',
        en: 'How strongly the cross-encoder reranker dominates the final ranking. 1.0 = pure reranker scores (default, best calibration), 0.5 = legacy 50/50 blend with RRF, 0.0 = reranker ignored. Only active when a reranker is configured.',
    },
    rerankBlendAlphaLookup: { de: 'Reranker-Gewicht (Lookup-Queries)', en: 'Reranker weight (lookup queries)' },
    rerankBlendAlphaLookupHelp: {
        de: 'Überschreibt das globale Reranker-Gewicht für Lookup-Anfragen (Named-Entity-Suche, Faktenfragen). Leer lassen oder -1 setzen, um das globale Gewicht zu erben. Empfohlen 0.2–0.4 in Themen mit vielen Templates (Projektprofile, Verträge), wo der Cross-Encoder strukturelle Chunks systematisch abwertet, während BM25 sie über exakte Term-Treffer korrekt findet.',
        en: 'Overrides the global reranker weight for lookup queries (named-entity, factoid). Leave empty or set -1 to inherit the global weight. Recommended 0.2–0.4 in template-heavy topics (project profiles, contracts) where the cross-encoder systematically downranks structural chunks while BM25 surfaces them correctly via exact term match.',
    },
    rerankBlendAlphaEnumeration: { de: 'Reranker-Gewicht (Aufzählungs-Queries)', en: 'Reranker weight (enumeration queries)' },
    rerankBlendAlphaEnumerationHelp: {
        de: 'Überschreibt das globale Reranker-Gewicht für Aufzählungsanfragen ("Welche Projekte…", "Liste alle…"). Leer lassen für globales Gewicht. Aufzählungen profitieren oft von einem niedrigeren α, weil BM25 die Vollständigkeit über exakte Treffer absichert.',
        en: 'Overrides the global reranker weight for enumeration queries ("Which projects…", "List all…"). Leave empty to inherit the global. Enumerations often benefit from lower α because BM25 anchors completeness via exact matches.',
    },
    rerankBlendAlphaComplexReasoning: { de: 'Reranker-Gewicht (Komplexe Anfragen)', en: 'Reranker weight (complex reasoning)' },
    rerankBlendAlphaComplexReasoningHelp: {
        de: 'Überschreibt das globale Reranker-Gewicht für komplexe / mehrstufige Anfragen. Leer lassen für globales Gewicht. Komplexe Anfragen profitieren typischerweise von einem höheren α (0.6–0.8) — semantisches Verständnis ist wichtiger als exakte Term-Treffer.',
        en: 'Overrides the global reranker weight for complex / multi-hop queries. Leave empty to inherit the global. Complex queries typically benefit from a higher α (0.6–0.8) — semantic understanding matters more than exact term match.',
    },
    rerankBlendAlphaEntity: { de: 'Reranker-Gewicht (Entitäts-Anfragen, nur Lookup-Route)', en: 'Reranker weight (entity-asking, lookup route only)' },
    rerankBlendAlphaEntityHelp: {
        de: 'Überschreibt das globale Reranker-Gewicht für Entitäts-Anfragen ("Welche Rolle übernimmt X?", "Wer ist Y?") — aber NUR wenn die Anfrage als `lookup` klassifiziert wurde. Auf `complex_reasoning` greift der Override nicht (der Proper-Noun-Extraktor feuert dort auf deutschen Begriffen wie "Best Practices" / "Künstliche Intelligenz" zu aggressiv). Auf Lookup-Anfragen hilft ein niedriges α (0.2–0.4) gegen Reranker-Sättigung — viele Lookalike-Chunks bekommen den gleichen Maxscore, die Chunks mit dem Entitätsnamen im contextual prefix verlieren ohne BM25-Boost. Leer lassen oder -1 = routen-spezifische Logik gewinnt.',
        en: 'Overrides the global reranker weight for entity-asking queries ("What role does X take?", "Who is Y?") — but ONLY when the route is `lookup`. Does NOT apply on `complex_reasoning` (the proper-noun extractor over-fires on German common nouns like "Best Practices" / "Künstliche Intelligenz"). On lookup queries a low α (0.2–0.4) recovers entity-prefix evidence from reranker saturation — many lookalike chunks tie at max reranker score, and only BM25 phrase evidence distinguishes the chunk that actually names the entity in its contextual prefix. Leave empty or -1 to fall through to per-route logic.',
    },
    topNLookup: { de: 'Top-N (Lookup-Queries)', en: 'Top-N (lookup queries)' },
    topNLookupHelp: {
        de: 'Überschreibt default_top_k für als Lookup klassifizierte Anfragen. 0 oder leer = default_top_k erben. Gültiger Bereich 1–50. Lookup-Anfragen kommen oft mit weniger Chunks aus (3–5), was Latenz und Kontextkosten reduziert.',
        en: 'Overrides default_top_k for queries classified as lookup. 0 or empty = inherit default_top_k. Valid range 1–50. Lookup queries often need fewer chunks (3–5), reducing latency and context cost.',
    },
    topNEnumeration: { de: 'Top-N (Aufzählungs-Queries)', en: 'Top-N (enumeration queries)' },
    topNEnumerationHelp: {
        de: 'Überschreibt default_top_k für als Aufzählung klassifizierte Anfragen ("Welche Projekte…", "Liste alle…"). 0 oder leer = default_top_k erben. Gültiger Bereich 1–50. Aufzählungen profitieren oft von einem höheren N (15–25), um die Vollständigkeit der Liste sicherzustellen.',
        en: 'Overrides default_top_k for queries classified as enumeration ("Which projects…", "List all…"). 0 or empty = inherit default_top_k. Valid range 1–50. Enumerations often benefit from a higher N (15–25) to anchor list completeness.',
    },
    topNComplexReasoning: { de: 'Top-N (Komplexe Anfragen)', en: 'Top-N (complex reasoning)' },
    topNComplexReasoningHelp: {
        de: 'Überschreibt default_top_k für komplexe / mehrstufige Anfragen. 0 oder leer = default_top_k erben. Gültiger Bereich 1–50. Mehrstufige Anfragen profitieren oft von einem mittleren N (8–12) – breiter Kontext für Reasoning, ohne den Reranker mit zu vielen Near-Peer-Kandidaten zu überlasten.',
        en: 'Overrides default_top_k for complex / multi-hop queries. 0 or empty = inherit default_top_k. Valid range 1–50. Multi-hop queries often benefit from a moderate N (8–12) – enough context for reasoning without overwhelming the reranker with near-peer candidates.',
    },
    rrfWeightVector: { de: 'RRF-Gewicht: Dichte Vektorsuche', en: 'RRF weight: dense vector retrieval' },
    rrfWeightVectorHelp: {
        de: 'Multiplikator für den Beitrag der dichten Vektorsuche (und Multi-Query-Varianten) bei der RRF-Fusion. Standard 1.0 = unverändertes Verhalten. Über 1.0 anheben für Themen, in denen semantische Ähnlichkeit über exakter Token-Treffer dominieren soll. Bereich 0–10.',
        en: 'Multiplier on the dense vector list (and multi-query variants) in RRF fusion. Default 1.0 = unchanged behavior. Raise above 1.0 for topics where semantic similarity should dominate over exact-token matches. Range 0–10.',
    },
    bm25SimpleArmEnabled: { de: 'BM25: zweiter Arm mit "simple"-Konfiguration', en: 'BM25: dual arm with "simple" config' },
    bm25SimpleArmEnabledHelp: {
        de: 'Aktiviert eine zweite tsvector-Spalte (vector_index_simple), die mit der `simple`-Textsuchkonfiguration aufgebaut ist — kleinschreibung + Tokenisierung, keine Stammbildung, keine sprachspezifischen Stoppwörter. Die Keyword-Suche ODER-fusioniert beide Arme, sodass Chunks treffen, deren Tokens der deutsche Stemmer sonst zerstören würde (Krüger → krug, Vorlage → vorlag). Setzt voraus, dass die Spalte über Migration 0012 / EnsureChunkTable angelegt und für bestehende Chunks zurückgefüllt wurde. Standard: aus.',
        en: 'Enables a second tsvector column (vector_index_simple) built with the `simple` text-search config — lowercase + tokenize, no stemming, no language-specific stop words. Keyword search OR-fuses both arms so chunks whose surface tokens the German stemmer would destroy (Krüger → krug, Vorlage → vorlag) still match. Requires the column to be present and backfilled via migration 0012 / EnsureChunkTable. Default: off.',
    },
    rrfWeightBM25: { de: 'RRF-Gewicht: BM25 Keyword-Suche', en: 'RRF weight: BM25 keyword retrieval' },
    rrfWeightBM25Help: {
        de: 'Multiplikator für den Beitrag der BM25-Keyword-Liste bei der RRF-Fusion. Standard 1.0 = unverändertes Verhalten. Über 1.0 anheben für deutschsprachige Themen mit Unternehmensdokumenten und vielen Named-Entity- und Aktenzeichen-Anfragen, wo exakte Token-Treffer entscheidend sind. Bereich 0–10.',
        en: 'Multiplier on the BM25 keyword list in RRF fusion. Default 1.0 = unchanged behavior. Raise above 1.0 for German topics of enterprise documents with many named-entity / docket-number queries where exact token match is decisive. Range 0–10.',
    },
    hnswEfSearch: { de: 'HNSW ef_search', en: 'HNSW ef_search' },
    hnswEfSearchHelp: {
        de: 'Steuert die Größe der HNSW-Kandidatenliste pro Query (pgvector `SET LOCAL hnsw.ef_search`). Höhere Werte erhöhen Recall und Latenz, niedrigere senken beides. Standard 150 ist ein konservativer Recall-Schwerpunkt; auf 80–120 senken, wenn Vektor-Suchlatenz das Bottleneck ist und Recall genug Reserve hat; auf 250–400 anheben, wenn HNSW-Recall in der Eval-Auswertung knapp ist. Bereich 1–1000; ungültige Werte fallen auf 150 zurück.',
        en: 'Controls the HNSW candidate list size per query (pgvector `SET LOCAL hnsw.ef_search`). Higher = more recall and more latency; lower = the opposite. Default 150 errs on the recall side; drop to 80–120 if vector-search latency is the bottleneck and recall has headroom; raise to 250–400 if HNSW recall is the limiting factor in eval. Range 1–1000; out-of-range values fall back to 150.',
    },
    mrlTwoPassEnabled: { de: 'MRL Zwei-Pass-Suche aktivieren', en: 'Enable MRL two-pass search' },
    mrlTwoPassEnabledHelp: {
        de: 'Matryoshka-Zwei-Pass-Retrieval: Der HNSW-Kandidatenscan läuft gegen eine 256-dim L2-normalisierte Projektion jedes Embeddings, anschließend werden die Kandidaten gegen den Voll-Dim-Vektor in Postgres re-ranked. Halbiert die Vektor-Suchlatenz auf hochdimensionalen Modellen (Qwen3-Embedding 4096-dim) ohne messbaren Recall-Verlust. Voraussetzung: Spalte `embedding_low` ist befüllt (wird automatisch von `EnsureChunkTable` und Migration 0009 angelegt). Aktivieren ohne Backfill liefert null Ergebnisse, bis re-indiziert wurde. Standard: aus.',
        en: 'Matryoshka two-pass retrieval: the HNSW candidate scan runs against a 256-dim L2-normalized projection of each embedding, then candidates are re-ranked against the full-dim vector inside Postgres. Roughly halves vector-search latency on high-dim models (Qwen3-Embedding 4096-dim) with no measurable recall loss. Requires the `embedding_low` column to be populated (created automatically by `EnsureChunkTable` and migration 0009). Toggling on without backfill yields zero results until re-indexed. Default: off.',
    },
    queryInstruction: { de: 'Query-Instruktion (Qwen3-Embedding)', en: 'Query instruction (Qwen3-Embedding)' },
    queryInstructionHelp: {
        de: 'Asymmetrische Einbettungsmodelle (Qwen3-Embedding) erwarten bei Suchanfragen einen Instruktions-Prefix ("Instruct: … \\nQuery: …"); Dokumente bleiben unverändert. Wirksam nur mit englischer Instruktion – deutsche Formulierungen haben in internen Messungen keinen Effekt (die spezialisierten Task-Heads wurden überwiegend auf englischem Text trainiert). Standardempfehlung oben ist bewusst breit formuliert: Die engere Variante "Given a web search query, retrieve relevant passages that answer the query" aus der Qwen3-Dokumentation verbessert Lookup-Fragen deutlich (+6 pp Recall), verschlechtert aber Aufzählungs- und Mehrschritt-Fragen drastisch (-21 pp bzw. -8 pp). Leer lassen für symmetrische Modelle (OpenAI, Cohere) oder wenn der Query-Mix keinen klaren Lookup-Schwerpunkt hat.',
        en: 'Asymmetric embedding models (Qwen3-Embedding) expect a query-side instruction prefix ("Instruct: … \\nQuery: …"); documents stay bare. Only English instructions are effective in internal measurements – German phrasings activated no specialized task head (the heads were trained predominantly on English text). The default recommendation above is deliberately broad: the narrower "Given a web search query, retrieve relevant passages that answer the query" from the Qwen3 docs boosts lookup queries (+6 pp recall) but drastically hurts enumeration and multi-hop queries (-21 pp and -8 pp). Leave empty for symmetric models (OpenAI, Cohere) or when the query mix isn\'t lookup-dominated.',
    },
    rerankUseChatTemplate: { de: 'Qwen3-Reranker Chat-Template (yes/no)', en: 'Qwen3-Reranker chat template (yes/no)' },
    rerankUseChatTemplateHelp: {
        de: 'Statt des generischen /rerank-Endpoints wird pro (Query, Dokument)-Paar eine Chat-Completion mit max_tokens=1 und top_logprobs=20 gesendet; der Relevanz-Score ist softmax("yes", "no") aus der First-Token-Verteilung – genau die Decision-Boundary, auf die Qwen3-Reranker trainiert wurde. Voraussetzungen: (1) Reranker-Modell ist eine Qwen3-Reranker-Variante (wird anhand des Modellnamens geprüft – nicht-Qwen3-Modelle nutzen automatisch den Legacy-Pfad), (2) Backend unterstützt top_logprobs auf /chat/completions (vLLM und sglang tun das). Fällt bei Fehlern automatisch auf den Legacy-/rerank-Pfad zurück. Kosten: 1 Chat-Call pro Dokument (bei N=50 ca. 150-300 ms mit Batching) – deutlich mehr als der Einzel-Call an /rerank, dafür kalibrierte Scores. Standard: aus.',
        en: 'Instead of hitting the generic /rerank endpoint, each (query, doc) pair goes through a chat completion with max_tokens=1 and top_logprobs=20; the relevance score is softmax("yes", "no") over the first-token distribution — exactly the decision boundary Qwen3-Reranker was trained for. Requires: (1) reranker model is a Qwen3-Reranker variant (checked via the model name; non-Qwen3 models automatically take the legacy path), (2) backend exposes top_logprobs on /chat/completions (vLLM and sglang do). Falls back automatically to the legacy /rerank endpoint on any error. Cost: 1 chat call per document (for N=50 pairs, ~150-300 ms with server-side batching) — noticeably more than the single /rerank call, but calibrated scores. Default: off.',
    },
    rerankInstruction: { de: 'Reranker-Instruktion (Qwen3)', en: 'Reranker instruction (Qwen3)' },
    rerankInstructionHelp: {
        de: 'Text, der in Qwen3s Reranker-Template für den "<Instruct>:"-Tag eingesetzt wird. Beeinflusst nur den Qwen3-Chat-Template-Pfad (Checkbox oben). Leer lassen = Qwen3-Standard aus der Modellkarte ("Given a web search query, retrieve relevant passages that answer the query"). Eine themenspezifische Formulierung kann die Scores verbessern, wenn der Standard nicht zum Query-Mix passt.',
        en: 'Text substituted into Qwen3\'s reranker template for the "<Instruct>:" tag. Only affects the Qwen3 chat-template path (checkbox above). Leave empty = Qwen3\'s default from the model card ("Given a web search query, retrieve relevant passages that answer the query"). A topic-specific phrasing can improve scores when the default doesn\'t match the query mix.',
    },
    cragEnabled: { de: 'Corrective RAG (Relevanzprüfung)', en: 'Corrective RAG (relevance check)' },
    cragEnabledHelp: {
        de: 'Bewertet jeden abgerufenen Chunk vor der Antwortgenerierung als relevant / mehrdeutig / irrelevant. Bei zu wenig relevanten Treffern wird die Anfrage einmal automatisch umformuliert oder die Antwort verweigert. Erhöht die Latenz um einen LLM-Call (~300–500 ms mit kleinem Modell), reduziert Halluzinationen bei schwachem Retrieval. Standard: aus.',
        en: 'Grades every retrieved chunk as relevant / ambiguous / irrelevant before answering. When too few are relevant, the query is rewritten once or the system abstains. Adds one LLM call (~300–500 ms with a small model) but cuts hallucinations on weak retrieval. Default: off.',
    },
    cragMinRelevantChunks: { de: 'CRAG: minimal relevante Chunks', en: 'CRAG: minimum relevant chunks' },
    cragMinRelevantChunksHelp: {
        de: 'Wie viele Chunks der Grader als "relevant" markieren muss, damit die Antwort direkt generiert wird. Darunter wird einmal mit umformulierter Anfrage erneut gesucht. Standard: 3.',
        en: 'How many chunks the grader must mark as "relevant" for the answer to proceed directly. Below this, the system retries once with a rewritten query. Default: 3.',
    },
    cragGraderModel: { de: 'CRAG: Grader-Modell', en: 'CRAG: grader model' },
    cragGraderModelHelp: {
        de: 'Optionales kleines/schnelles Modell, das nur für die Relevanzbewertung benutzt wird (z.B. gpt-4o-mini, gemma-3-4b). Leer = Standard-Chat-Modell des Themas. Spart Kosten und Latenz.',
        en: 'Optional small/fast model used only for the relevance grader (e.g. gpt-4o-mini, gemma-3-4b). Empty = use the topic’s default chat model. Cuts cost and latency.',
    },
    contextualEnrichment: { de: 'Kontextuelle Chunk-Anreicherung', en: 'Contextual Chunk Enrichment' },
    contextualEnrichmentHelp: { de: 'Beim Importieren wird jeder Chunk per LLM mit einer Kontextbeschreibung angereichert, um die Suchgenauigkeit zu verbessern. Erhöht die Verarbeitungszeit und API-Kosten. Gilt nur für neu importierte Quellen.', en: 'During ingestion, each chunk is enriched with an LLM-generated context description to improve search accuracy. Increases processing time and API costs. Only applies to newly ingested sources.' },
    contextualEnrichmentModel: { de: 'Modell für kontextuelle Anreicherung', en: 'Contextual enrichment model' },
    contextualEnrichmentModelHelp: { de: 'Modell, das während der Ingestion für die Chunk-Kontextgenerierung verwendet wird. Leer = Standard-Chat-Modell des Themas. Ein kleineres/schnelleres Modell hält den Ingestion-Durchsatz hoch.', en: "Model used to generate chunk context during ingestion. Empty = use the topic’s default chat model. A smaller/faster model keeps ingestion throughput high." },
    fileInjectionFlagged: { de: 'Verdächtiger Text', en: 'Suspicious text' },
    fileInjectionFlaggedHelp: { de: 'Ihr Text enthält Formulierungen, die wie Anweisungen an die KI aussehen (mögliche Prompt-Injection). Nur ein Hinweis: Die Quellen werden normal importiert und durchsucht.', en: 'Their text contains phrases that read like instructions to the AI (possible prompt injection). Advisory only: the sources are indexed and searched as usual.' },
    fileInjectionSummaryOne: { de: '1 Quelle mit verdächtigem Text', en: '1 source with suspicious text' },
    fileInjectionSummaryMany: { de: '{count} Quellen mit verdächtigem Text', en: '{count} sources with suspicious text' },
    fileInjectionSummaryMore: { de: 'und {count} weitere', en: 'and {count} more' },
    colSuspicious: { de: 'Verdächtig', en: 'Flagged' },
    colInjectionFlagged: { de: 'Quellen mit verdächtigem Text', en: 'Sources with suspicious text' },
    ingestScreeningEnabled: { de: 'Prompt-Injection-Screening beim Import', en: 'Prompt-injection screening on ingest' },
    ingestScreeningEnabledHelp: { de: 'Prüft den geparsten Text von Quellen aus externen Anbindungen (RSS, Confluence, Git, Crawl) auf anweisungsartige Formulierungen und markiert Treffer. Rein informativ: der Import, das Chunking und die Suche bleiben unverändert, es wird nur ein Hinweis in der Quellenliste gesetzt. Eigene Uploads werden nie geprüft.', en: 'Screens the parsed text of sources from external connections (RSS, Confluence, git, crawl) for instruction-shaped phrases and flags any hit. Advisory only: ingestion, chunking and retrieval are unchanged, a badge in the source list is the entire effect. Your own uploads are never screened.' },
    ingestScreeningWindowRunes: { de: 'Screening-Fenster (Zeichen)', en: 'Screening window (characters)' },
    ingestScreeningWindowRunesHelp: { de: 'Breite des gleitenden Fensters, in dem nach anweisungsartigen Formulierungen gesucht wird (Schrittweite: halbes Fenster, damit ein Treffer an der Fenstergrenze nicht verloren geht). Standard 600, erlaubt 100–5000. Wirkt nur auf neu importierte Quellen.', en: 'Width of the sliding window the screen matches in (it steps by half a window, so a phrase on a boundary is still seen). Default 600, allowed 100–5000. Only applies to newly ingested sources.' },
    lateChunkingEnabled: { de: 'Late Chunking (Jina-Stil)', en: 'Late chunking (Jina-style)' },
    lateChunkingEnabledHelp: {
        de: 'Beim Importieren wird das gesamte Dokument in einem Aufruf an einen Long-Context-Embedder geschickt; pro Chunk wird ein gepoolter Vektor zurückgegeben, der Kontext über Chunk-Grenzen hinweg enthält. Setzt voraus, dass der konfigurierte Embedding-Endpunkt das Feld `late_chunking: true` versteht (Jina-kompatibel). Andere Anbieter ignorieren das Feld und liefern Standard-Embeddings. Kontextuelle Anreicherung bleibt unabhängig nutzbar: der Prefix wird weiterhin in der Datenbank gespeichert und über BM25 / Chat-Prompt verwendet, aber NICHT in den Embedding-Input des Late-Chunking-Pfads gemischt. Gilt nur für neu importierte Quellen.',
        en: 'During ingestion, the whole document is sent in one call to a long-context embedder; one pooled vector per chunk is returned with full document context baked in. Requires the configured embedding endpoint to understand the `late_chunking: true` flag (Jina-compatible). Other providers silently ignore it and return standard embeddings. Contextual enrichment stays independent: the LLM prefix is still stored on the row and feeds BM25 / chat-time prompts, but is NOT concatenated into the late-chunked embedding input. Only applies to newly ingested sources.',
    },
    lateChunkingMaxInputTokens: { de: 'Late-Chunking Token-Budget pro Aufruf', en: 'Late-chunking per-call token budget' },
    lateChunkingMaxInputTokensHelp: {
        de: 'Maximales Token-Budget (cl100k_base-Schätzung) pro Embedding-Aufruf. Dokumente, deren Chunks dieses Budget überschreiten, werden in aufeinanderfolgende Fenster aufgeteilt; kein Chunk wird zwischen Fenstern geteilt. Standard 8192 — auf das Kontextfenster des Embedders abstimmen.',
        en: 'Maximum token budget (cl100k_base estimate) per embedding call. Documents whose chunks exceed the budget are split into successive windows; no chunk is split across windows. Default 8192 — set to match the embedder context window.',
    },
    embeddingBatchSize: { de: 'Embedding-Batchgröße', en: 'Embedding batch size' },
    embeddingBatchSizeHelp: {
        de: 'Anzahl der Chunks pro Embedding-API-Aufruf während der Ingestion. Der wichtigste Durchsatz-Regler für Massen-Re-Ingests (z. B. nach einem Embedder-Wechsel). Standard 20 — auf das Batch-Limit des Embedding-Anbieters abstimmen.',
        en: "Number of chunks sent per embedding API call during ingestion. The main throughput knob for bulk re-ingests (e.g. after an embedder change). Default 20 — set to match the embedding provider's batch limit.",
    },
    useKbDefaultModel: { de: 'Standardmodell des Themas verwenden', en: "Use the topic’s default model" },
    factcheckInChat: { de: 'Antworten im Chat verifizieren', en: 'Verify answers in chat' },
    factcheckInChatHelp: { de: 'Führt eine Verifizierung jeder Antwort nach dem Streaming durch; das Ergebnis erscheint als Badge neben den Zitaten.', en: 'Runs a verification pass on every answer after streaming completes; the result appears as a badge next to citations.' },
    chatTurnBudgetSeconds: { de: 'Turn-Budget: Wall-Clock (Sekunden)', en: 'Turn budget: wall-clock (seconds)' },
    chatTurnBudgetSecondsHelp: {
        de: 'Maximale Wartezeit pro Chat-Turn in Sekunden. 0 = unbegrenzt (Default). Wenn überschritten, brechen alle Orchestratoren (Agentic-Hops, Plan-Execute-Iterationen, DAG-Levels) graceful ab und antworten mit den bisher gesammelten Belegen — keine Halb-Antworten. Empfohlen für Produktiv-Setups: 60–120. Bereich 0–600.',
        en: 'Max wall-clock per chat turn in seconds. 0 = unlimited (default). On exhaustion, every orchestrator (agentic hops, plan-execute iterations, DAG levels) breaks gracefully and answers from the chunks already gathered — no half-answers. Recommended for production: 60–120. Range 0–600.',
    },
    chatTurnBudgetTokens: { de: 'Turn-Budget: Tokens (kumulativ)', en: 'Turn budget: tokens (cumulative)' },
    chatTurnBudgetTokensHelp: {
        de: 'Maximale LLM-Tokens (Prompt + Completion) pro Turn. 0 = unbegrenzt (Default). Wird über die existierende aibudget-Infrastruktur angewendet — Plan-Execute zählt automatisch alle LLM-Calls (Plan / Iterate / Final-Answer). Bereich 0–2.000.000.',
        en: 'Max cumulative LLM tokens (prompt + completion) per turn. 0 = unlimited (default). Applied via the existing aibudget infrastructure — plan-execute counts all LLM calls automatically (plan / iterate / final-answer). Range 0–2,000,000.',
    },
    chatTurnBudgetToolCalls: { de: 'Turn-Budget: Tool-Calls', en: 'Turn budget: tool calls' },
    chatTurnBudgetToolCallsHelp: {
        de: 'Maximale MCP-Tool-Aufrufe pro Turn (Registry.Dispatch) über alle registrierten Tools — kb_search, keyword_search, chunk_read, document_outline, calculator, sql_query, graph_search, memory_*, code_exec usw. 0 = unbegrenzt (Default). Bereich 0–100.',
        en: 'Max MCP tool calls per turn (Registry.Dispatch) across every registered tool — kb_search, keyword_search, chunk_read, document_outline, calculator, sql_query, graph_search, memory_*, code_exec, etc. 0 = unlimited (default). Range 0–100.',
    },
    chatKBRouterEnabled: { de: 'Themen-Router (automatische Themenwahl)', en: 'Topic router (automatic topic selection)' },
    chatKBRouterEnabledHelp: {
        de: 'Wenn aktiviert UND der Chat-Request `?route=auto` mitsendet, fragt ein kleiner LLM-Call welches Thema die Frage am ehesten beantwortet, und überschreibt die URL-kb_id mit der gewählten. Pflichtvoraussetzung: Themen müssen eine Beschreibung (knowledge_bases.description) haben — leere Beschreibungen senken die Routing-Qualität deutlich. Standard: aus.',
        en: 'When on AND the chat request carries `?route=auto`, a small LLM call asks which topic most likely answers the query, and overrides the URL kb_id with the chosen one. Hard requirement: topics need a description (knowledge_bases.description) — empty descriptions degrade routing quality. Default: off.',
    },
    chatPlanExecuteDAGIterative: { de: 'Iterativer DAG-Critic', en: 'Iterative DAG critic' },
    chatPlanExecuteDAGIterativeHelp: {
        de: 'Wenn aktiviert UND Plan-Execute-DAG läuft: ein LLM-Critic feuert nach jedem topologischen Level und kann (a) "continue" — Plan unverändert weiterlaufen, (b) "add_nodes" — neue Sub-Knoten anhängen (Width/Depth-Cap respektiert), (c) "prune_nodes" — ausstehende Knoten als redundant streichen, (d) "answer_now" — Ausführung stoppen, sofort antworten. Kosten: ein zusätzlicher LLM-Call pro Level. Voraussetzung: chat_plan_execute_dag muss an sein. Standard: aus.',
        en: 'When on AND plan-execute DAG mode is active: an LLM critic fires after each topological level and can (a) "continue" — plan unchanged, (b) "add_nodes" — append new sub-nodes (width/depth cap enforced), (c) "prune_nodes" — drop pending nodes as redundant, (d) "answer_now" — stop execution, synthesise immediately. Cost: one extra LLM call per level. Requires chat_plan_execute_dag to be on. Default: off.',
    },
    chatPlanExecuteDAGIterativeModel: { de: 'Critic Modell-Override', en: 'Critic model override' },
    chatPlanExecuteDAGIterativeModelHelp: {
        de: 'LLM für den iterativen DAG-Critic. Leer = chat_plan_execute_model fällt durch (selbst leer = Standard des Themas). Empfohlen: kleines schnelles Modell — Critic ist Klassifikation, kein Reasoning.',
        en: 'LLM used for the iterative DAG critic. Empty falls back to chat_plan_execute_model (which falls back to the topic’s default). Recommended: a small fast model — the critic is classification, not reasoning.',
    },
    chatSelfRAGEnabled: { de: 'Self-RAG Verifier', en: 'Self-RAG verifier' },
    chatSelfRAGEnabledHelp: {
        de: 'Wenn aktiviert ERSETZT (nicht ergänzt) Self-RAG den Faktualitäts-Verifier: ein einziger LLM-Call produziert ISREL (per-Quelle Relevanz), ISSUP (per-Aussage Belegung — füttert das Refine-Gate) und ISUSE (Gesamt-Antwort-Brauchbarkeit). Bei ISUSE = "no" oder "partial" forciert das Refine-Gate den holistic-Modus (komplette Neuformulierung). Mutually exclusive mit chat_factuality_verifier_enabled — wenn beide an sind, gewinnt Self-RAG. Standard: aus.',
        en: 'When on, Self-RAG REPLACES (not augments) the factuality verifier: one LLM call produces ISREL (per-source relevance), ISSUP (per-claim support — feeds the refine gate) and ISUSE (overall-answer usefulness). On ISUSE = "no" or "partial", the refine gate forces holistic mode (full rewrite). Mutually exclusive with chat_factuality_verifier_enabled — when both are on, Self-RAG wins. Default: off.',
    },
    chatSelfRAGModel: { de: 'Self-RAG Modell-Override', en: 'Self-RAG model override' },
    chatSelfRAGModelHelp: {
        de: 'LLM für die Self-RAG-Verifikation. Leer = Standard-Chat-Modell des Themas. Empfohlen: Gemma/Qwen3 4B-Klasse — Strukturierte-Output-Aufgabe, kein Reasoning.',
        en: 'LLM used for Self-RAG verification. Empty = the topic’s default chat model. Recommended: Gemma/Qwen3 4B class — structured-output task, not reasoning.',
    },
    agentSectionLongmem: { de: 'Long-Term-Memory', en: 'Long-term memory' },
    chatLongmemEnabled: { de: 'Long-Term-Memory pro Nutzer', en: 'Per-user long-term memory' },
    chatLongmemEnabledHelp: {
        de: 'Wenn aktiviert: am Turn-Ende extrahiert ein LLM-Call dauerhafte Fakten über den Nutzer; am nächsten Turn-Anfang werden die relevantesten dem System-Prompt vorangestellt. WARNUNG: aktiviert keine Daten-Extraktion auf Datenschutz-relevanten Deployments BEVOR der "My memory" UI-Drawer (Per-Eintrag-Löschung + Bulk-Clear + JSON-Export) im Frontend implementiert ist — DSGVO Art. 15/17/20 erfordern diese Funktionen. Migration 0045 muss angewendet sein. Standard: aus.',
        en: 'When on: at turn end an LLM call extracts durable facts about the user; at the next turn the most-relevant ones are prepended to the system prompt. WARNING: do NOT enable on privacy-sensitive deployments before the "My memory" UI drawer (per-entry delete + bulk clear + JSON export) ships — GDPR Art. 15/17/20 require these. Migration 0045 must be applied. Default: off.',
    },
    chatLongmemMinSalience: { de: 'Minimum-Salience-Schwelle', en: 'Min salience threshold' },
    chatLongmemMinSalienceHelp: {
        de: 'Fakten mit Salience unter diesem Wert werden NICHT gespeichert. Bereich 0.0–1.0; Default 0.5. Niedriger = mehr Fakten landen ab (mehr Rauschen, Identitäts-Drift); höher = nur Identitäts-starke Fakten.',
        en: 'Facts with salience below this value are NOT stored. Range 0.0–1.0; default 0.5. Lower = more facts land (noisier, identity drift); higher = only identity-strength facts.',
    },
    chatLongmemRecallTopK: { de: 'Recall: top-k Fakten pro Turn', en: 'Recall: top-k facts per turn' },
    chatLongmemRecallTopKHelp: {
        de: 'Anzahl Fakten, die pro Turn dem System-Prompt vorangestellt werden. Bereich 1–20; Default 5. Höhere Werte explodieren die Token-Kosten je Turn — der meiste Signal-Mehrwert liegt in den Top 3-5.',
        en: 'How many facts get prepended to the system prompt per turn. Range 1–20; default 5. Higher values blow up per-turn token cost — most signal lift is in the top 3-5.',
    },
    chatLongmemDecayDays: { de: 'Decay-Halbwertszeit (Tage)', en: 'Decay half-life (days)' },
    chatLongmemDecayDaysHelp: {
        de: 'Halbwertszeit der Recency-Komponente im Recall-Score. Bereich 1–365; Default 30. Niedriger = Fakten altern schneller raus (gut für projekt-gebundene Arbeit, wo veraltete Fakten irreführen); höher = Identitäts-Fakten bleiben länger sichtbar.',
        en: 'Half-life of the recency component in the recall score. Range 1–365; default 30. Lower = facts age out faster (good for project-tied work where stale facts mislead); higher = identity facts stay visible longer.',
    },
    chatLongmemExtractionModel: { de: 'Modell-Override für Fakten-Extraktion', en: 'Model override for fact extraction' },
    chatLongmemExtractionModelHelp: {
        de: 'LLM für die Salient-Fact-Extraktion. Leer = Standard-Chat-Modell des Themas. Empfohlen: kleines schnelles Modell — die Aufgabe ist Structured-Output, nicht Reasoning.',
        en: 'LLM used for salient-fact extraction. Empty = the topic’s default chat model. Recommended: a small fast model — the task is structured output, not reasoning.',
    },
    chatGraphRoutingEnabled: { de: 'Graph-Routing (GraphRAG-Heuristik)', en: 'Graph routing (GraphRAG heuristic)' },
    chatGraphRoutingEnabledHelp: {
        de: 'Wenn aktiviert UND eine complex_reasoning-Frage Token enthält, die als Aliase in kg_entities bekannt sind: ein `graph_traversal`-Trajectory-Event feuert mit den passenden Entities. Voraussetzung: kg_extraction_enabled muss vorher gelaufen sein, sonst landet jede Frage im `db_error`-Bucket. Der tool-aware Planner kann graph_search bereits selbständig auswählen — diese Heuristik ist der zusätzliche Pfad für die nicht-orchestrierten complex_reasoning-Fragen. Standard: aus.',
        en: 'When on AND a complex_reasoning query contains tokens known as aliases in kg_entities: a `graph_traversal` trajectory event fires with the matched entities. Prerequisite: kg_extraction_enabled must have run, otherwise every query lands in the `db_error` bucket. The tool-aware planner can already pick graph_search itself — this heuristic adds the non-orchestrated complex_reasoning path. Default: off.',
    },
    kgExtractionEnabled: { de: 'Wissensgraph-Extraktion (KG)', en: 'Knowledge-graph extraction (KG)' },
    kgExtractionEnabledHelp: {
        de: 'Wenn aktiviert: pro Chunk ein zusätzlicher LLM-Call extrahiert benannte Entitäten + Beziehungen, persistiert in kg_entities und kg_edges. Die Wahrscheinlichkeit, dass diese Stage GraphRAG-Recall-Gewinne bringt, hängt stark vom Korpus ab — der Plan rechnet 3-5× höhere Ingestion-Kosten ein, größtenteils durch Provider-Auto-Caching des Document-Prefix abgemildert. Voraussetzung: Migration 0044 angewendet. Standard: aus.',
        en: 'When on: each chunk runs an extra LLM call to extract named entities + relations, persisted to kg_entities and kg_edges. Whether this stage delivers GraphRAG recall gains depends heavily on the corpus — the plan budgets 3-5× ingestion cost, mostly offset by provider auto-caching of the document prefix. Requires migration 0044 applied. Default: off.',
    },
    kgExtractionModel: { de: 'KG-Extraktor: Modell-Override', en: 'KG extractor: model override' },
    kgExtractionModelHelp: {
        de: 'Modell für die KG-Extraktion. Leer = Standard-Chat-Modell des Themas. Empfohlen: ein kleines schnelles Modell — die Aufgabe ist Structured-Output, nicht Reasoning.',
        en: 'Model used for KG extraction. Empty = the topic’s default chat model. Recommended: a small fast model — the task is structured output, not reasoning.',
    },
    raptorEnabled: { de: 'RAPTOR hierarchische Indizierung', en: 'RAPTOR hierarchical indexing' },
    raptorEnabledHelp: {
        de: 'Wenn aktiviert: pro Quelle wird beim Ingest ein Zusammenfassungs-Baum (RAPTOR) aufgebaut — Leaf-Chunks werden via K-Means geclustert, jeder Cluster wird vom Fast-Tier-LLM zusammengefasst, die Zusammenfassung wird als regulärer Chunk (node_kind=\'summary\') eingebettet. Zusammenfassungen und Leaves konkurrieren im unveränderten BM25 + Vector + Reranker-Pool. Kosten: LLM beim Ingest; null zur Anfragezeit. Erfordert Migration 0046. Schließt sich mit parent_child_enabled aus. Standard: aus.',
        en: 'When on: each ingested source builds a RAPTOR summary tree — leaf chunks cluster via K-means, each cluster is summarised by the fast-tier LLM, the summary is embedded as a regular chunk (node_kind=\'summary\'). Summaries and leaves compete in the unchanged BM25 + vector + reranker pool. Cost: LLM at ingest, zero at query time. Requires migration 0046. Mutually exclusive with parent_child_enabled. Default: off.',
    },
    raptorMinChunks: { de: 'RAPTOR: Minimale Leaf-Chunks pro Quelle', en: 'RAPTOR: minimum leaf chunks per source' },
    raptorMinChunksHelp: {
        de: 'Quellen unter dieser Leaf-Anzahl werden übersprungen — die Cluster-Mathematik degeneriert bei kleinem N. Standard: 25. Bereich: [5, 200].',
        en: 'Sources below this leaf count are skipped — cluster math degenerates at small N. Default: 25. Range: [5, 200].',
    },
    raptorMaxLevels: { de: 'RAPTOR: Maximale Baumtiefe', en: 'RAPTOR: maximum tree levels' },
    raptorMaxLevelsHelp: {
        de: 'Harte Obergrenze für die Baumtiefe. Die meisten Quellen erreichen vorher die Wurzel; der Cap ist ein Schutz gegen pathologische Konfigurationen. Standard: 4. Bereich: [2, 8].',
        en: 'Hard cap on tree depth. Most sources reach a single root before this; the cap is a circuit breaker against pathological configurations. Default: 4. Range: [2, 8].',
    },
    raptorBranchingFactor: { de: 'RAPTOR: Verzweigungsfaktor', en: 'RAPTOR: branching factor' },
    raptorBranchingFactorHelp: {
        de: 'Zielgröße eines Clusters pro Ebene: k = ceil(N / Faktor). Höher = breitere, flachere Bäume. Das RAPTOR-Paper verwendet 5. Bereich: [2, 20].',
        en: 'Target cluster size at each level: k = ceil(N / factor). Higher = wider, shallower trees. The RAPTOR paper uses 5. Range: [2, 20].',
    },
    raptorSummaryModel: { de: 'RAPTOR: Zusammenfassungs-Modell', en: 'RAPTOR: summary model' },
    raptorSummaryModelHelp: {
        de: 'Per-Task-Override für das Zusammenfassungs-LLM. Leer → Fast-Tier-Resolver (per-task → model_tier_fast → Chat-Modell des Themas). Aufgabe ist Structured-Output (≤4 Sätze, Entitäten/Daten erhalten) — ein kleines schnelles Modell genügt.',
        en: 'Per-task override for the summary LLM. Empty → fast-tier resolver (per-task → model_tier_fast → the topic’s chat model). Task is constrained-output (≤4 sentences, preserve entities/dates) — a small fast model does well.',
    },
    raptorParentChildConflict: {
        de: 'Konflikt mit Parent-Child-Chunking — RAPTOR wird beim Ingest übersprungen, solange parent_child_enabled aktiv ist.',
        en: 'Conflicts with parent-child chunking — RAPTOR will be skipped at ingest while parent_child_enabled is on.',
    },
    chatPlanExecuteToolAware: { de: 'Tool-aware DAG-Planner', en: 'Tool-aware DAG planner' },
    chatPlanExecuteToolAwareHelp: {
        de: 'Wenn aktiviert UND Plan-Execute-DAG-Modus läuft: der Planner-LLM bekommt einen Tool-Katalog (kb_search, keyword_search, sql_query, calculator, …) und wählt pro DAG-Knoten das passende Tool. Ohne diesen Schalter geht jeder Knoten via kb_search. Voraussetzung: chat_plan_execute_dag muss an sein. Standard: aus.',
        en: 'When on AND plan-execute DAG mode is active: the planner LLM gets a tool catalog (kb_search, keyword_search, sql_query, calculator, …) and picks the right tool per DAG node. Without this toggle every node goes through kb_search. Requires chat_plan_execute_dag to be on. Default: off.',
    },
    chatAnswerToolsEnabled: { de: 'Antwort-LLM darf MCP-Tools aufrufen', en: 'Answer-LLM may call MCP tools' },
    chatAnswerToolsEnabledHelp: {
        de: 'Wenn aktiviert, bekommt der Antwort-generierende LLM die volle MCP-Tool-Liste (außer code_exec) über native OpenAI-Function-Calling und kann mid-turn rechnen, SQL abfragen, erneut kb_search aufrufen usw. Wirkt auf den Lookup/Enumeration-Pfad UND den Deep-Chat/Agentic-Pfad. Plan-Execute und Supervisor sind nicht betroffen (haben ihren eigenen Plan-Zeit-Tool-Mechanismus). Voraussetzung: der Chat-Model-Endpoint MUSS tools+tool_calls nativ können (verifiziert mit gemma-4-26b-A4B-it via vLLM/LiteLLM). Standard: aus.',
        en: 'When on, the answer-generating LLM receives the full MCP tool list (except code_exec) via native OpenAI function calling and can run arithmetic, query SQL, re-call kb_search, etc. mid-turn. Covers BOTH the lookup/enumeration path and the deep-chat/agentic path. Plan-execute and supervisor orchestrators are unaffected (they have their own plan-time tool mechanism). PREREQUISITE: the chat model endpoint MUST support tools+tool_calls natively (verified on gemma-4-26b-A4B-it via vLLM/LiteLLM). Default: off.',
    },
    chatWebSearchEnabled: { de: 'Websuche im Chat anbieten', en: 'Offer web search in chat' },
    chatWebSearchEnabledHelp: {
        de: 'Zeigt im Chat-Eingabefeld den Schalter „Websuche"; schaltet ihn jemand ein, bekommt die Antwort-LLM für diese Nachricht das Tool web_search. Voraussetzung: die Web-Suche ist im Tab „Suchanbieter" aktiviert und mit Google-Zugangsdaten eingerichtet – sonst lehnt der Server solche Nachrichten ab. Gilt global. Standard: aus.',
        en: 'Shows the "Web search" toggle in the chat composer; when a user turns it on, the answer LLM gets the web_search tool for that message. Requires web search to be enabled and configured with Google credentials on the Search Providers tab — otherwise the server refuses such messages. Global setting. Default: off.',
    },
    chatAnswerToolsMaxRounds: { de: 'Antwort-Tools: max. Runden', en: 'Answer tools: max rounds' },
    chatAnswerToolsMaxRoundsHelp: {
        de: 'Obergrenze für Tool-Call-Runden pro Chat-Turn, bevor ein erzwungener tool_choice="none"-Abschluss ausgelöst wird. Gültiger Bereich [1,10]; out-of-range fällt auf den Default zurück. Höhere Werte = teurere Turns mit potenziell mehreren Tool-Hops; niedriger = strenger gekappt. Standard: 5.',
        en: 'Hard cap on tool-call rounds per chat turn before a forced tool_choice="none" finish kicks in. Valid range [1,10]; out-of-range falls back to the default. Higher values = more costly turns with potentially multiple tool hops; lower = stricter cap. Default: 5.',
    },
    chatCodeExecEnabled: { de: 'Code-Ausführung (code_exec)', en: 'Code execution (code_exec)' },
    chatCodeExecEnabledHelp: {
        de: 'Wenn aktiviert, kann das Modell im allgemeinen Chat Python-Code ausführen, mit den Dateien des Chats rechnen und neue Dateien erstellen (z. B. Diagramme und Tabellen). Der Code läuft isoliert und ohne Netzwerk. Die Chats in Themen nutzen das Tool nicht. Voraussetzung: der Sandbox-Dienst ist eingerichtet (SANDBOX_URL und SANDBOX_TOKEN). Gilt global. Standard: aus.',
        en: 'When on, the model can run Python code in the general chat, work with the files of the chat and create new ones (such as charts and tables). The code runs isolated and without network access. Chats in topics do not use the tool. Requires the sandbox service (SANDBOX_URL and SANDBOX_TOKEN). Global setting. Default: off.',
    },
    chatTabularQueryEnabled: { de: 'Strukturierte Tabellen-Abfrage (table_query)', en: 'Structured spreadsheet query (table_query)' },
    chatTabularQueryEnabledHelp: {
        de: 'Wenn aktiviert, werden hochgeladene Tabellen (.xlsx/.xls/.csv) beim Ingest in native typisierte Postgres-Tabellen materialisiert (statt eingebettet), und das table_query-Tool beantwortet exakte Lookups/Aggregationen/Sortierungen per Read-only-SQL. Erfordert Migration 0048 und die Read-only-Rolle (JUSTRAG_DB_URL_READONLY) mit den GRANTs auf das tabular-Schema. Standard: aus. Nach Aktivierung Tabellen neu ingesten.',
        en: 'When on, uploaded spreadsheets (.xlsx/.xls/.csv) are materialized at ingest into native-typed Postgres tables (instead of embedded), and the table_query tool answers exact lookups / aggregations / filter-sort via read-only SQL. Requires migration 0048 and the read-only role (JUSTRAG_DB_URL_READONLY) with the tabular-schema GRANTs. Default: off. Re-ingest spreadsheets after enabling.',
    },
    chatTabularChartsEnabled: { de: 'Diagramme in Antworten', en: 'Charts in answers' },
    chatTabularChartsEnabledHelp: {
        de: 'Wenn aktiviert UND das Thema Tabellendaten hat, erhält der Antwort-Prompt eine Anleitung, Ergebnisse als ```chart-Block (Recharts-JSON) auszugeben, den die Oberfläche rendert. Aggregationen via table_query (SQL GROUP BY). Modellabhängig — bei ungültigem JSON zeigt die Oberfläche einen Fallback. Standard: aus.',
        en: 'When on AND the topic has tabular data, the answer prompt gains guidance to emit results as a ```chart block (Recharts JSON) that the UI renders. Aggregations via table_query (SQL GROUP BY). Model-dependent — the UI shows a fallback on invalid JSON. Default: off.',
    },
    chatTabularRouterEnabled: { de: 'Tabellen-Router', en: 'Tabular router' },
    chatTabularRouterEnabledHelp: {
        de: 'Deterministische Vorstufe, die Tabellenfragen in validiertes, schreibgeschütztes SQL übersetzt, bevor auf die normale Suche zurückgefallen wird. Kill-Switch — wirkt nur zusammen mit der strukturierten Tabellen-Abfrage (chat_tabular_query_enabled). Standard: an.',
        en: 'Deterministic pre-pass that turns table questions into validated read-only SQL before falling back to normal retrieval. Kill switch — effective only together with the structured spreadsheet query (chat_tabular_query_enabled). Default: on.',
    },
    chatTabularRouterModel: { de: 'Tabellen-Router: Modell', en: 'Tabular router: model' },
    chatTabularRouterModelHelp: {
        de: 'Fast-Tier-Modell für die SQL-Generierung und -Reparatur des Routers. Fällt zurück auf model_tier_fast, wenn leer.',
        en: 'Fast-tier model for the router’s SQL generation and repair. Falls through to model_tier_fast when empty.',
    },
    chatTabularRouterMaxRows: { de: 'Tabellen-Router: max. Zeilen', en: 'Tabular router: max rows' },
    chatTabularRouterMaxRowsHelp: {
        de: 'Obergrenze für die Zeilenanzahl im Ergebnis der vom Router erzeugten SQL-Abfrage. Gültiger Bereich [10, 1000]; out-of-range fällt auf den Default zurück. Standard: 200.',
        en: 'Row cap on the router-generated SQL query’s result set. Valid range [10, 1000]; out-of-range falls back to the default. Default: 200.',
    },
    chatTabularRouterMaxRepairs: { de: 'Tabellen-Router: max. Reparaturversuche', en: 'Tabular router: max repairs' },
    chatTabularRouterMaxRepairsHelp: {
        de: 'Anzahl der LLM-Reparaturversuche, wenn das generierte SQL die Validierung oder Ausführung nicht besteht. 0 deaktiviert Reparaturen. Gültiger Bereich [0, 5]; out-of-range fällt auf den Default zurück. Standard: 3.',
        en: 'Number of LLM repair attempts allowed when the generated SQL fails validation or execution. 0 disables repairs. Valid range [0, 5]; out-of-range falls back to the default. Default: 3.',
    },
    chatTabularRouterTimeoutMs: { de: 'Tabellen-Router: Timeout (ms)', en: 'Tabular router: timeout (ms)' },
    chatTabularRouterTimeoutMsHelp: {
        de: 'Zeitbudget für SQL-Generierung und -Ausführung des Routers, bevor auf die normale Suche zurückgefallen wird. Gültiger Bereich [500, 30000]; out-of-range fällt auf den Default zurück. Standard: 5000.',
        en: 'Wall-clock budget for the router’s SQL generation and execution before it gives up and falls back to normal retrieval. Valid range [500, 30000]; out-of-range falls back to the default. Default: 5000.',
    },
    chatTabularRouterSchemaMaxTokens: { de: 'Tabellen-Router: Schema-Budget (Tokens)', en: 'Tabular router: schema budget (tokens)' },
    chatTabularRouterSchemaMaxTokensHelp: {
        de: 'Token-Budget für die Tabellenschema-Beschreibung, die in den SQL-Generierungs-Prompt des Routers eingefügt wird. Gültiger Bereich [1000, 60000]; out-of-range fällt auf den Default zurück. Standard: 12000.',
        en: 'Token budget for the table-schema description injected into the router’s SQL-generation prompt. Valid range [1000, 60000]; out-of-range falls back to the default. Default: 12000.',
    },
    chatTabularGuidanceMaxTokens: { de: 'Tabellen-Hinweise: Zusammenfassungs-Budget (Tokens)', en: 'Tabular guidance: summary budget (tokens)' },
    chatTabularGuidanceMaxTokensHelp: {
        de: 'Token-Budget für die Katalog-Zusammenfassung, die in den Antwort-Systemprompt eingefügt wird (getrennt vom Schema-Budget des Tabellen-Routers oben). Gültiger Bereich [1000, 30000]; out-of-range fällt auf den Default zurück. Standard: 6000.',
        en: 'Token budget for the catalog summary folded into the answer system prompt (separate from the tabular router’s schema budget above). Valid range [1000, 30000]; out-of-range falls back to the default. Default: 6000.',
    },
    chatCorpusTableEnabled: { de: 'Aktivieren', en: 'Enable' },
    chatCorpusTableEnabledHelp: {
        de: 'Erkennt automatisch Anfragen wie „vergleiche/liste alle X über diese Dokumente" und beantwortet sie mit einer strukturierten Map-Reduce-Tabelle. ACHTUNG: ein schneller LLM-Aufruf pro einbezogener Quelle.',
        en: 'Auto-detects "compare/list all X across these documents" queries and answers with a structured map-reduce table. CAUTION: one fast-tier LLM call per in-scope source.',
    },
    chatCorpusTableModel: { de: 'Korpus-Tabelle: Modell-Override', en: 'Corpus table: model override' },
    chatCorpusTableModelHelp: {
        de: 'Modell für Spaltenplanung + Extraktion pro Quelle. Fällt zurück auf model_tier_fast, dann das Chat-Modell des Themas.',
        en: 'Model for column planning + per-source extraction. Falls through to model_tier_fast, then the topic’s chat model.',
    },
    chatCorpusTableMaxFiles: { de: 'Korpus-Tabelle: max. Quellen', en: 'Corpus table: max sources' },
    chatCorpusTableMaxFilesHelp: {
        de: 'Obergrenze der pro Anfrage verarbeiteten Quellen (Standard 50). Darüber hinausgehende Quellen werden verworfen und die Tabelle als gekürzt markiert.',
        en: 'Hard cap on sources processed per query (default 50). Excess sources are dropped and the table is flagged truncated.',
    },
    chatCorpusTableConcurrency: { de: 'Korpus-Tabelle: Parallelität', en: 'Corpus table: concurrency' },
    chatCorpusTableConcurrencyHelp: {
        de: 'Maximale parallele Extraktionsaufrufe pro Quelle (Standard 6).',
        en: 'Max parallel per-source extraction calls (default 6).',
    },
    chatCorpusTableRouterLlmEnabled: { de: 'Korpus-Tabelle: LLM-Router-Bestätigung', en: 'Corpus table: LLM router confirm' },
    chatCorpusTableRouterLlmEnabledHelp: {
        de: 'Nach dem Keyword-Router eine schnelle Ja/Nein-LLM-Bestätigung einholen, bevor die teure Map-Reduce-Verarbeitung läuft (Standard an). Ausschalten, um die Keyword-Trefferrate zu prüfen.',
        en: 'After the keyword router fires, confirm with a fast-tier yes/no LLM call before running the expensive map-reduce (default on). Turn off to audit the keyword firing rate.',
    },
    chatKBRouterMinConfidence: { de: 'Themen-Router: Mindest-Konfidenz', en: 'Topic router: min confidence' },
    chatKBRouterMinConfidenceHelp: {
        de: 'Top-1-Konfidenz-Schwelle, ab der der Router das Thema übernimmt. Drunter: outcome=fallback_all, kb_id der URL bleibt erhalten. Bereich 0.0–1.0; Default 0.6. Niedriger = mehr Auto-Routing, mehr Fehlpicks; höher = sicherer aber mehr Fallbacks auf das manuell gewählte Thema.',
        en: 'Top-1 confidence threshold above which the router accepts its pick. Below: outcome=fallback_all, the URL kb_id stays. Range 0.0–1.0; default 0.6. Lower = more auto-routing + more mispicks; higher = safer but more fallbacks to the manually chosen topic.',
    },
    chatFactualityGateEnabled: { de: 'Faktualitäts-Gate (Antwort revidieren)', en: 'Factuality gate (refine answer)' },
    chatFactualityGateEnabledHelp: {
        de: 'Wenn aktiviert UND der Faktualitäts-Verifier (site_config: chat_factuality_verifier_enabled) ≥1 Aussage als unsupported/contradicted markiert, läuft eine Refine-Runde: ein zusätzlicher LLM-Call schreibt die geflaggten Aussagen quellengestützt um (surgical bei 1–3 Claims, holistic ab 4). Der Verifier prüft die überarbeitete Antwort einmalig nach. Erweitert die Post-Response-Latenz um einen LLM-Call (~1–3 s). Standard: aus.',
        en: 'When on AND the factuality verifier (site_config: chat_factuality_verifier_enabled) flags ≥1 unsupported/contradicted claim, a refine round runs: one extra LLM call rewrites the flagged claims with source backing (surgical for 1–3 claims, holistic for 4+). The verifier re-checks the refined answer once. Adds ~1–3 s to post-response latency. Default: off.',
    },
    chatFactualityGateMaxRefines: { de: 'Maximale Refine-Runden', en: 'Max refine rounds' },
    chatFactualityGateMaxRefinesHelp: {
        de: 'Anzahl der Refine-Runden pro Turn (0–2, Standard 1). 0 deaktiviert effektiv das Gate, ohne den Master-Schalter zu kippen. Werte > 1 sind reserviert für eine zukünftige Erweiterung; aktuelle Implementierung läuft maximal eine Runde.',
        en: 'Number of refine rounds per turn (0–2, default 1). Setting 0 effectively disables the gate without flipping the master toggle. Values >1 reserved for a future extension; the current implementation runs at most one round.',
    },
    citationValidationEnabled: { de: 'Zitate prüfen (n-gram)', en: 'Validate citations (n-gram)' },
    citationValidationEnabledHelp: {
        de: 'Per-Zitat-Validator (deterministisch n-Gram, optional ergänzt um semantischen Ähnlichkeits-Fallback). Standard ein. Wenn der n-Gram-Check eine Quelle nicht im Antwortsatz findet, läuft eine zweite Cosine-Ähnlichkeitsprüfung zwischen Antwortfenster und Quelle (Schwelle s. unten); paraphrasierte aber inhaltlich richtige Zitate werden so nicht mehr fälschlich als verdächtig markiert. Verifizierte Zitate erscheinen unauffällig (semantisch verifizierte mit dezentem Unterstrich), nur als verdächtig erkannte Zitate werden mit ⚠ und Tooltip versehen.',
        en: 'Per-citation validator (deterministic n-gram, optionally augmented by a semantic-similarity fallback). Default on. When the n-gram check fails to find a source in the answer sentence, a second cosine-similarity check runs between the answer window and the cited source (threshold below); paraphrased-but-correct citations are no longer falsely flagged. Verified citations render quietly (semantic-verified with a subtle underline); only suspect citations get the ⚠ badge and tooltip.',
    },
    citationValidationSemanticThreshold: { de: 'Semantik-Schwellenwert (Citation-Fallback)', en: 'Semantic threshold (citation fallback)' },
    citationValidationSemanticThresholdHelp: {
        de: 'Cosine-Ähnlichkeitsuntergrenze, ab der der semantische Fallback ein zuvor n-Gram-fehlgeschlagenes Zitat als verifiziert markiert (Method="semantic"). Bereich 0.0–1.0; Standard 0.85. Niedrigere Werte sind großzügiger (mehr paraphrasierte Zitate werden anerkannt, mehr Halluzinationen schlüpfen durch); höhere Werte sind strenger (weniger falsche Positive auf der Verdächtig-Seite, mehr falsche Negative auf der Verifiziert-Seite).',
        en: 'Cosine-similarity floor at which the semantic fallback flips a previously n-gram-failed citation to verified (Method="semantic"). Range 0.0–1.0; default 0.85. Lower values are more lenient (more paraphrased citations are accepted; more hallucinations slip through); higher values are stricter (fewer false positives on the suspect side, more false negatives on the verified side).',
    },
    adaptiveRoutingEnabled: { de: 'Adaptive Pipeline-Wahl (Latenz-Optimierung)', en: 'Adaptive routing (latency optimization)' },
    adaptiveRoutingEnabledHelp: {
        de: 'Wenn aktiviert: für Anfragen, die der Query-Klassifikator als Lookup einstuft (kurze Faktenfragen ohne Aufzählungs- oder Vergleichsmarker), wird CRAG für diesen einzelnen Aufruf abgeschaltet — auf der dominanten Anfragenklasse spart das ~300-500 ms Grader-Latenz pro Antwort. Auswirkung: Reranker/Sandwich-Order/MMR/BM25-Floor laufen unverändert; nur die zusätzliche LLM-basierte Relevanzbewertung entfällt. Aufzählungen, komplexe Anfragen sowie Anfragen mit explizitem Enhance="rewrite/expand/spell" behalten CRAG. Standard: aus (existierende Deployments unverändert). Ergebnisse pro Anfrage in `rag_adaptive_routing_decision_total{action}` sichtbar.',
        en: 'When on: for queries the query classifier labels lookup (short factual questions without enumeration or comparison markers), CRAG is disabled for this single call — saves ~300-500 ms grader latency per response on the dominant traffic class. Impact: reranker / sandwich order / MMR / BM25 floor all run unchanged; only the extra LLM-based relevance grading goes away. Enumeration queries, complex queries, and queries with explicit Enhance="rewrite/expand/spell" keep CRAG. Default: off (existing deployments unchanged). Per-request decisions are visible in `rag_adaptive_routing_decision_total{action}`.',
    },
    stepBackEnabled: { de: 'Step-back-Retrieval (komplexe Anfragen)', en: 'Step-back retrieval (complex reasoning queries)' },
    stepBackEnabledHelp: {
        de: 'Wenn aktiviert: für als komplex (mehrstufig) klassifizierte Anfragen wird zusätzlich zur Original-Query eine breitere "Step-back"-Variante per LLM generiert. Beide Varianten werden parallel gesucht und ihre Kandidaten vor Reranking fusioniert. Erweitert den Kandidatenpool für Anfragen, deren Antwort über mehrere Konzepte verteilt ist. Standard: aus. Kosten: ~50 ms LLM-Aufruf pro betroffener Anfrage; Lookup- und Aufzählungs-Anfragen sind nicht betroffen.',
        en: 'When on: for queries classified as complex (multi-hop), a broader "step-back" variant is generated via LLM alongside the original query. Both variants are searched in parallel and their candidates fused before reranking. Widens the candidate pool for queries whose answer spans multiple concepts. Default: off. Cost: ~50 ms LLM call per matching query; lookup and enumeration queries are unaffected.',
    },
    queryCacheEnabled: { de: 'Semantischer Query-Cache', en: 'Semantic query cache' },
    queryCacheEnabledHelp: {
        de: 'Cached vollständige Suchergebnisse anhand des Query-Embeddings. Sub-Millisekunden-Antwort bei exakter Wiederholung, ~5-15 ms bei semantisch ähnlicher Paraphrase oberhalb der Ähnlichkeitsschwelle. Standard: aus, bis ein Soak-Test eine Trefferquote >5% bestätigt — bei niedrigerer Quote überwiegen die Cache-Lookup-Kosten den Latenzgewinn.',
        en: 'Caches full search results by query embedding. Sub-millisecond on exact match, ~5-15 ms on semantic paraphrase above the similarity threshold. Default: off until a soak test validates >5% hit rate — at lower hit rates, cache-lookup overhead outweighs the latency gain.',
    },
    queryCacheSimilarityThreshold: { de: 'Query-Cache: Ähnlichkeitsschwelle', en: 'Query cache: similarity threshold' },
    queryCacheSimilarityThresholdHelp: {
        de: 'Mindest-Cosinus-Ähnlichkeit zwischen einer eingehenden Query und einem gecachten Query-Embedding für einen Cache-Hit. Bereich (0, 1]; Standard 0.96. Höhere Werte (0.98+) verlangen quasi identische Anfragen — wenig Hits, sehr wenige False Positives. Niedrigere Werte (0.92) erhöhen die Hit-Rate, riskieren aber, dass semantisch ähnliche aber unterschiedliche Anfragen falsche Ergebnisse zurückgeben.',
        en: 'Minimum cosine similarity between an incoming query and a cached query embedding for a cache hit. Range (0, 1]; default 0.96. Higher values (0.98+) require near-identical queries — fewer hits, very few false positives. Lower values (0.92) raise hit rate but risk semantically similar but distinct queries returning the wrong results.',
    },
    queryCacheTtlHours: { de: 'Query-Cache: TTL (Stunden)', en: 'Query cache: TTL (hours)' },
    queryCacheTtlHoursHelp: {
        de: 'Lebensdauer eines Cache-Eintrags in Stunden. Bereich 1–720 (1 Stunde bis 30 Tage); Standard 24. Niedrigere Werte erhöhen die Frische bei Inhaltsänderungen, kosten aber Hit-Rate. Bei aktivem Re-Ingestion-Workflow auf 1–6 Stunden senken; bei statischen Themen bis 168 (1 Woche) erhöhen.',
        en: 'Lifetime of a cache entry in hours. Range 1–720 (1 hour to 30 days); default 24. Lower values keep results fresh against content changes but cost hit rate. Drop to 1–6 hours when re-ingestion is active; raise to 168 (1 week) on static topics.',
    },
    ragasSamplingEnabled: { de: 'RAGAS-Sampling (kontinuierliche Qualitätsmessung)', en: 'RAGAS sampling (continuous quality measurement)' },
    ragasSamplingEnabledHelp: {
        de: 'Wenn aktiviert: für einen konfigurierbaren Anteil der abgeschlossenen Chat-Antworten (s. Rate unten) wird ein Hintergrund-Asynq-Task auf QueueBatch eingereiht, der den bestehenden eval.Judge gegen die Antwort laufen lässt (Faithfulness, Answer-Relevance, Context-Precision). Ergebnisse landen als Prometheus-Histogramme `rag_ragas_*_score` plus Outcome-Counter `rag_ragas_sample_total{outcome}`. Standard: aus. Kosten: drei zusätzliche LLM-Aufrufe pro gesamplete Antwort (mit dem im Thema konfigurierten Chat-Modell, Temperature=0.0 für Reproduzierbarkeit). Drop-in für Drift-Erkennung im Produktionsverkehr — den Goldenset-Eval ersetzt es nicht.',
        en: 'When on: for a configurable fraction of completed chat responses (see rate below), a background Asynq task on QueueBatch runs the existing eval.Judge against the response (faithfulness, answer relevance, context precision). Results land as Prometheus histograms `rag_ragas_*_score` plus the outcome counter `rag_ragas_sample_total{outcome}`. Default: off. Cost: three additional LLM calls per sampled response (using the chat model configured per topic at temperature=0.0 for reproducibility). Drop-in for production-traffic drift detection — does not replace the golden-set eval.',
    },
    ragasSamplingRate: { de: 'RAGAS-Sampling-Rate', en: 'RAGAS sampling rate' },
    ragasSamplingRateHelp: {
        de: 'Wahrscheinlichkeit, mit der eine abgeschlossene Antwort an den RAGAS-Judge weitergeleitet wird. Bereich 0.0–1.0; Standard 0.0 (nichts wird gesampelt, auch wenn der Master-Schalter oben an ist). Empfehlung: mit 0.01 (1%) starten, Kosten in den Prometheus-Counters beobachten, dann nach Bedarf anpassen. Bei 100 Anfragen/Tag und Rate 0.05 ergibt das ~5 Samples/Tag = 15 Judge-LLM-Aufrufe/Tag — klein genug für stabile Wochen-Trends ohne nennenswerte Zusatzkosten.',
        en: 'Probability that a completed response is forwarded to the RAGAS judge. Range 0.0–1.0; default 0.0 (nothing is sampled even when the master switch above is on). Recommended starting point: 0.01 (1%), watch the Prometheus counters, then adjust as needed. At 100 queries/day with rate 0.05 you get ~5 samples/day = 15 judge LLM calls/day — small enough for stable weekly trends without meaningful additional cost.',
    },
    ragasSamplesRetentionDays: { de: 'RAGAS-Stichproben: Aufbewahrung (Tage)', en: 'RAGAS samples: retention (days)' },
    ragasSamplesRetentionDaysHelp: {
        de: 'Wie viele Tage ein einzelnes RAGAS-Stichprobenergebnis in ragas_samples aufbewahrt wird, bevor die nächtliche Bereinigung es löscht. Bereich 1–3650; Standard 90. Global (nicht pro Thema) — betrifft die Rohdaten hinter der 24-Std.-Spalte in der Themen-Übersicht und die RAGAS-Prometheus-Metriken, nicht die Metriken selbst.',
        en: 'How many days a single RAGAS sample result stays in ragas_samples before the nightly cleanup deletes it. Range 1–3650; default 90. Global (not per topic) — affects the raw rows behind the 24h column in the topic overview and the RAGAS Prometheus metrics, not the metrics themselves.',
    },
    chatCitationSpansEnabled: { de: 'Zitat-Fundstellen (wortgenaue Belegstelle)', en: 'Citation spans (verbatim quote match)' },
    chatCitationSpansEnabledHelp: {
        de: 'Wenn aktiviert: zitiert der Antworttext [N], extrahiert ein Fast-Tier-Modell nach der Antwort ein wörtliches Zitat aus der jeweiligen Quelle und prüft es exakt gegen den Chunk-Text; die gefundene Fundstelle (Rune-Offsets in die Quelle) wird im Quellen-Popover als hervorgehobene Textstelle angezeigt statt des bisherigen 320-Zeichen-Ausschnitts. Ein zusätzlicher Modellaufruf pro Antwort, zeitbudgetiert (s. Timeout unten); bei Fehler oder Timeout bleibt die bisherige Zitatprüfung unverändert bestehen. Standard: aus.',
        en: 'When on: for each [N] the answer cites, a fast-tier model extracts a verbatim quote from that source after the answer and checks it exactly against the chunk text; the resulting span (rune offsets into the source) is shown as a highlighted passage in the source popover instead of the old flat 320-char snippet. One extra model call per response, time-boxed (see timeout below); on error or timeout the existing citation validation is unchanged. Default: off.',
    },
    chatCitationSpansMaxSources: { de: 'Zitat-Fundstellen: max. Quellen', en: 'Citation spans: max sources' },
    chatCitationSpansMaxSourcesHelp: {
        de: 'Obergrenze für unterschiedliche Quellen, die pro Antwort in einem Aufruf an die Fundstellen-Extraktion gehen. Bereich 1–50; Standard 12. Höhere Werte decken mehr Zitate ab, verlängern aber den Prompt und damit die Latenz des Modellaufrufs.',
        en: 'Upper bound on distinct sources sent to the span-extraction call per response. Range 1–50; default 12. Higher values cover more citations but lengthen the prompt and the model call\'s latency.',
    },
    chatCitationSpansTimeoutMs: { de: 'Zitat-Fundstellen: Timeout (ms)', en: 'Citation spans: timeout (ms)' },
    chatCitationSpansTimeoutMsHelp: {
        de: 'Zeitbudget für den Fundstellen-Modellaufruf in Millisekunden. Bereich 1000–60000; Standard 8000. Läuft die Extraktion nicht rechtzeitig durch, bleibt die bisherige Zitatprüfung unverändert bestehen — die Post-Response-Verarbeitung wartet nicht länger.',
        en: 'Time budget for the span-extraction model call, in milliseconds. Range 1000–60000; default 8000. If extraction doesn\'t finish in time, the existing citation validation is left unchanged — post-response processing never waits longer.',
    },
    chatConflictSurfacingEnabled: { de: 'Widersprüchliche Quellen erkennen', en: 'Surface conflicting sources' },
    chatConflictSurfacingEnabledHelp: {
        de: 'Wenn aktiviert: nachdem die Quellen für eine Antwort feststehen, vergleicht ein Fast-Tier-Modell sie in EINEM Aufruf darauf, ob zwei Quellen sich widersprechen oder ob eine eine andere ersetzt (neuere Fassung). Gefundene Widersprüche werden dem Antwortprompt als Vorgabe mitgegeben („nenne den Widerspruch, stelle die neuere Fassung dar“), auf der Nachricht gespeichert und im Chat als Hinweis angezeigt. Läuft nur, wenn mindestens zwei verschiedene Quellen im Kontext stehen; welche Quelle neuer ist, wird ausschließlich aus published_at/created_at abgeleitet. Bei Fehler oder Timeout wird die Antwort unverändert erzeugt. Standard: aus.',
        en: 'When on: once the sources for an answer are fixed, a fast-tier model compares them in ONE call for pairs that contradict each other or supersede one another (newer version). Findings are injected into the answer prompt as a requirement ("state the disagreement, present the newer version"), stored on the message and shown in the chat as a badge. Only runs when at least two distinct sources are in context; which source is newer is derived from published_at/created_at alone. On error or timeout the answer is produced unchanged. Default: off.',
    },
    chatConflictModel: { de: 'Widersprüche: Modell', en: 'Conflicts: model' },
    chatConflictModelHelp: {
        de: 'Fast-Tier-Modell für den Vergleichsaufruf. Leer lassen, um model_tier_fast zu verwenden (und ersatzweise das Chat-Modell des Themas).',
        en: 'Fast-tier model for the comparison call. Leave empty to use model_tier_fast (falling back to the topic\'s chat model).',
    },
    chatConflictMaxChunks: { de: 'Widersprüche: max. Quellen', en: 'Conflicts: max sources' },
    chatConflictMaxChunksHelp: {
        de: 'Obergrenze für Quellen, die pro Antwort in einem Aufruf verglichen werden (die am besten bewerteten zuerst). Bereich 2–30; Standard 12. Höhere Werte decken mehr Quellenpaare ab, verlängern aber den Prompt und damit die Latenz des Aufrufs.',
        en: 'Upper bound on sources compared per response in the single call (top-scoring first). Range 2–30; default 12. Higher values cover more pairs but lengthen the prompt and the call\'s latency.',
    },
    chatConflictTimeoutMs: { de: 'Widersprüche: Timeout (ms)', en: 'Conflicts: timeout (ms)' },
    chatConflictTimeoutMsHelp: {
        de: 'Zeitbudget für den Vergleichsaufruf in Millisekunden. Bereich 1000–30000; Standard 6000. Läuft der Vergleich nicht rechtzeitig durch, wird die Antwort ohne Widerspruchshinweis erzeugt — die Antwort wartet nie länger.',
        en: 'Time budget for the comparison call, in milliseconds. Range 1000–30000; default 6000. If it doesn\'t finish in time, the answer is produced with no conflict addendum and no badge — the answer never waits longer.',
    },
    chatAnswerDegenerateRunLimit: { de: 'Abbruch bei Zeichenwiederholung (Runen)', en: 'Degenerate-run guard (runes)' },
    chatAnswerDegenerateRunLimitHelp: {
        de: 'Maximale Länge einer ununterbrochenen Wiederholung — desselben Zeichens („____“) oder eines 2–4-Zeichen-Musters („ababab“) — in einer Antwort. Wird sie überschritten, bricht der Server die laufende Modellgenerierung ab, entfernt die Wiederholung aus der gespeicherten Antwort und hängt einen Hinweis an; der Rest des Chat-Turns läuft normal weiter. Standard 400 (liegt über jeder realistischen Markdown-Trennlinie, z. B. 300 Bindestriche). 0 schaltet die Prüfung vollständig ab; andere Werte außerhalb 50–100000 fallen auf 400 zurück. Gilt für alle Antwort-Oberflächen (Web-Chat, öffentliche API, OpenAI-kompatibel, MCP).',
        en: 'Maximum length of an unbroken repetition — of one character ("____") or of a 2–4-character pattern ("ababab") — allowed in an answer. Beyond it the server aborts the running completion, strips the run from the stored answer and appends a notice; the rest of the chat turn proceeds normally. Default 400 (above any realistic Markdown rule, e.g. a 300-dash table rule). 0 disables the check entirely; other values outside 50–100000 fall back to 400. Applies to every answering surface (web chat, public API, OpenAI-compat, MCP).',
    },
    chatAgenticEnabled: { de: 'Agentischer Chat-Loop (Multi-Hop Suche)', en: 'Agentic chat loop (multi-hop search)' },
    chatAgenticEnabledHelp: {
        de: 'Wenn aktiviert: für Anfragen, die der Query-Klassifikator als komplex einstuft (Vergleichs- / Synthese-Fragen, mehrteilig), führt der Chat-Handler statt der bestehenden 2-Schritt-Recherche eine adaptive Multi-Hop-Schleife aus. Pro Hop nach dem ersten fragt ein LLM-Richter, ob die bisherigen Quellen die Frage vollständig beantworten — falls nein, schlägt er eine fokussierte Folgeanfrage vor. Stops früh wenn (a) der Richter sagt "genug", (b) keine neuen Chunks dazukommen, oder (c) das Hop-Budget aufgebraucht ist. Standard: aus. Kosten: 1-2 zusätzliche LLM-Aufrufe (kleines Modell), 1-2 zusätzliche Suchen pro betroffener Anfrage. Wirkt nur im Streaming-Modus auf complex_reasoning-Anfragen ohne explizites Enhance — andere Anfragen behalten den bestehenden Pfad.',
        en: 'When on: for queries the query classifier labels complex (comparison / synthesis / multi-part), the chat handler runs an adaptive multi-hop loop instead of the existing 2-step research. Each hop after the first asks an LLM critic whether the accumulated sources fully answer the question — if not, the critic proposes a focused follow-up query. Stops early when (a) the critic says "enough", (b) no new chunks were added, or (c) the hop budget is exhausted. Default: off. Cost: 1-2 extra LLM calls (small model) and 1-2 extra searches per affected query. Only fires in streaming mode for complex_reasoning queries without an explicit Enhance — other queries keep the existing path.',
    },
    chatAgenticMaxHops: { de: 'Agentisches Chat-Hop-Budget', en: 'Agentic chat hop budget' },
    chatAgenticMaxHopsHelp: {
        de: 'Maximale Anzahl Suchschritte, die der agentische Loop ausführt. Bereich 1–5; Standard 3 (1 initiale Suche + bis zu 2 vom Richter gesteuerte Folgeanfragen). 1 entspricht einer Single-Shot-Suche ohne Richter (zum Testen der Verkabelung). 4–5 für tief verschachtelte Mehrschritt-Fragen, kostet entsprechend mehr Latenz. Out-of-range-Werte fallen auf 3 zurück.',
        en: 'Maximum number of search steps the agentic loop performs. Range 1–5; default 3 (1 initial search + up to 2 critic-driven follow-ups). 1 is equivalent to a single-shot search with no critic (useful for testing the wiring). 4–5 for deeply nested multi-hop questions, with proportional latency cost. Out-of-range values fall back to 3.',
    },
    chatSupervisorEnabled: { de: 'Supervisor-Orchestrator (Klassifikation → Spezialist)', en: 'Supervisor orchestrator (classify → specialist)' },
    chatSupervisorEnabledHelp: {
        de: 'Wenn aktiviert: für complex_reasoning-Anfragen (ohne explizites Enhance) bevorzugt der Dispatcher den Supervisor-Pfad. Ein Klassifikations-Schritt routet die Anfrage an einen Spezialisten (Retriever ODER Enumerator), der eine Suche ausführt; die Antwortgenerierung bleibt unverändert. Hat Vorrang vor Plan-Execute / Agentic / Standard-Pfad, wenn mehrere Orchestratoren aktiv sind. Standard: aus.',
        en: 'When on: for complex_reasoning queries (without explicit Enhance), the dispatcher prefers the Supervisor path. One classification step routes the query to a single specialist (Retriever OR Enumerator) which runs a search; answer generation is unchanged. Takes priority over Plan-Execute / Agentic / standard path when multiple orchestrators are enabled. Default: off.',
    },
    chatSupervisorMultiSpecialist: { de: 'Supervisor: parallele Multi-Spezialisten-Dispatch', en: 'Supervisor: parallel multi-specialist dispatch' },
    chatSupervisorMultiSpecialistHelp: {
        de: 'Erweitert den Supervisor: bei Enumerations-Absicht laufen Retriever UND Enumerator parallel statt nur einer, und ihre Treffer werden per Reciprocal Rank Fusion (dedupliziert nach Chunk-ID) zusammengeführt — gut für zusammengesetzte Fragen mit Listen- UND Reasoning-Anteil. Fail-open: schlägt ein Spezialist fehl, zählt das Ergebnis des anderen. Ohne den Master-Schalter "Supervisor-Orchestrator" oben wirkungslos. Standard: aus.',
        en: 'Extends the Supervisor: on enumeration intent the Retriever AND Enumerator run in parallel instead of just one, and their hits merge via Reciprocal Rank Fusion (deduplicated by chunk ID) — helps compound queries that have both a list aspect and a reasoning aspect. Fail-open: if one specialist errors, the other\'s result still counts. No-op unless the "Supervisor orchestrator" master toggle above is on. Default: off.',
    },
    chatPlanExecuteEnabled: { de: 'Plan-and-Execute für komplexe Reasoning-Anfragen', en: 'Plan-and-Execute for complex reasoning queries' },
    chatPlanExecuteEnabledHelp: {
        de: 'Wenn aktiviert UND der Master-Schalter "Agentischer Chat-Loop" oben aktiv ist: für complex_reasoning-Anfragen (ohne explizites Enhance) bevorzugt der Dispatcher den Plan-and-Execute-Pfad statt des bestehenden Multi-Hop-Loops. Drei Stufen: (1) Plan-LLM zerlegt die Frage in 1–N Teilfragen, (2) parallele Suche pro Teilfrage mit RRF-Fusion, (3) Iterations-LLM entscheidet pro Runde "search" (mit fokussierten Folgefragen) oder "answer". Die Generate-Stufe (Antwortgenerierung) bleibt unverändert. Standard: aus. Kosten: ein zusätzlicher Plan-LLM-Aufruf (~1.5–3 s) plus 0–N Iterations-LLM-Aufrufe. Nur für Streaming-complex_reasoning-Anfragen — andere Pfade unberührt.',
        en: 'When on AND the master "Agentic chat loop" toggle above is also on: for complex_reasoning queries (without explicit Enhance), the dispatcher prefers the Plan-and-Execute path over the existing multi-hop loop. Three stages: (1) Plan LLM decomposes the question into 1–N sub-queries, (2) parallel search per sub-query with RRF fusion, (3) Iterate LLM decides per round between "search" (with focused follow-ups) or "answer". The Generate stage (answer rendering) is unchanged. Default: off. Cost: one extra Plan LLM call (~1.5–3 s) plus 0–N Iterate LLM calls. Only fires for streaming complex_reasoning queries — other paths untouched.',
    },
    chatPlanExecuteMaxSubQueries: { de: 'Plan-Stufe: Max. Teilfragen', en: 'Plan stage: max sub-queries' },
    chatPlanExecuteMaxSubQueriesHelp: {
        de: 'Obergrenze für die Anzahl der Teilfragen, die die Plan-Stufe ausgeben darf. Bereich 1–5; Standard 3. 1 entspricht einer Pass-Through-Plan-Stufe (LLM gibt nur die Originalfrage als einzige Teilfrage zurück), 5 ist die Obergrenze für stark mehrteilige Fragen. Höhere Werte erhöhen die Embedding- und ANN-Kosten der Plan-Stufe linear. Werte außerhalb der Range fallen auf 3 zurück.',
        en: 'Cap on how many sub-queries the Plan stage may emit. Range 1–5; default 3. 1 makes the Plan stage a pass-through (LLM returns the original question as the single sub-query), 5 is the upper bound for heavily multi-part questions. Higher values linearly increase the Plan stage\'s embedding and ANN cost. Out-of-range values fall back to 3.',
    },
    chatPlanExecuteMaxIterations: { de: 'Iterations-Stufe: Max. Runden', en: 'Iterate stage: max rounds' },
    chatPlanExecuteMaxIterationsHelp: {
        de: 'Obergrenze für die Anzahl der Iterationsrunden nach der Plan-Stufe. Bereich 1–5; Standard 3. Jede Runde fragt ein LLM, ob die bisherigen Chunks die Frage beantworten — bei "search" werden 1–3 fokussierte Folgequeries ausgeführt, bei "answer" wird die Schleife beendet. Zusätzlich Hard-Stop bei 2 aufeinanderfolgenden Runden ohne neue Chunks (No-Progress) und bei Erschöpfung des Token-Budgets. Werte außerhalb der Range fallen auf 3 zurück.',
        en: 'Cap on iteration rounds after the Plan stage. Range 1–5; default 3. Each round asks an LLM whether the accumulated chunks answer the question — "search" runs 1–3 focused follow-up queries; "answer" exits the loop. Additional hard-stops on 2 consecutive zero-add rounds (no-progress) and on token-budget exhaustion. Out-of-range values fall back to 3.',
    },
    chatPlanExecuteTokenBudget: { de: 'Token-Budget pro Lauf', en: 'Token budget per run' },
    chatPlanExecuteTokenBudgetHelp: {
        de: 'Gesamt-LLM-Token-Budget für einen Plan-and-Execute-Lauf (Plan-Aufruf plus alle Iterations-Aufrufe). Bereich 2000–32000; Standard 8000. Wenn die Summe der Tokens (Prompt + Completion) das Budget überschreitet, beendet die Iterations-Schleife sofort und springt zur Generate-Stufe mit den bisher gesammelten Chunks (Outcome-Label: budget_exhausted). Schutz gegen Reflection-Theatre und kostenausartende Endlos-Schleifen. Werte außerhalb der Range fallen auf 8000 zurück.',
        en: 'Total LLM-token budget for one Plan-and-Execute run (Plan call plus all Iterate calls). Range 2000–32000; default 8000. When token usage (prompt + completion) exceeds the budget, the Iterate loop exits immediately and proceeds to the Generate stage with whatever chunks were accumulated (outcome label: budget_exhausted). Guards against reflection-theatre and cost-runaway loops. Out-of-range values fall back to 8000.',
    },
    chatPlanExecuteModel: { de: 'Plan-and-Execute Modell-Override', en: 'Plan-and-Execute model override' },
    chatPlanExecuteModelHelp: {
        de: 'Optionaler LLM-Modellname für die Plan- und Iterations-Aufrufe. Leer bedeutet: erbt vom agentischen Chat-Modell (typisch das Enrichment-Modell). Setzen, wenn ein speziell günstigeres oder schnelleres Modell für die Plan-/Iterations-Steuerung verwendet werden soll, ohne das Antwort-LLM zu ändern.',
        en: 'Optional LLM model name for the Plan and Iterate calls. Empty means: inherit from the agentic chat model (typically the enrichment model). Set when a cheaper or faster model should drive Plan / Iterate decisions without changing the answer-generation LLM.',
    },
    parentChildEnabled: { de: 'Parent-Child-Chunking (Small-to-Big)', en: 'Parent-child chunking (small-to-big)' },
    parentChildEnabledHelp: {
        de: 'Wenn aktiviert: Neue Ingestionen splitten Dokumente zweifach — Parent-Chunks (Standard 512 Tokens) für den LLM-Kontext, Child-Chunks (Standard 128 Tokens) für die Suche. Bei einem Treffer wird der Parent-Inhalt dem LLM präsentiert, nicht der gefundene Child. Bestehende Chunks bleiben unverändert (parent_chunk_id IS NULL → Legacy-Flat-Pfad). Standard: aus. Aktivierung erfordert Re-Ingestion betroffener Themen (über die Admin-Oberfläche oder den re-embedding Asynq-Task). Erwartete Verbesserung: präzisere Retrieval-Treffer auf Named-Entity-Lookups bei gleichzeitig reicherem Kontext für die Antwort. Kosten: ~25% mehr Embedding-Aufrufe (mehr Children pro Dokument), ~75% weniger Enrichment-LLM-Aufrufe (Prefix lebt am Parent, nicht pro Child).',
        en: 'When on: new ingestions split documents twice — parent chunks (default 512 tokens) for the LLM context, child chunks (default 128 tokens) for retrieval. When a child matches, the parent content is presented to the LLM, not the matched child. Existing chunks pass through unchanged (parent_chunk_id IS NULL → legacy flat path). Default: off. Activating requires re-ingestion of affected topics (via the admin UI or the re-embedding asynq task). Expected gain: tighter retrieval cosine similarity on named-entity lookups while still giving the LLM richer context for the answer. Cost: ~25% more embedding calls (more children per document), ~75% fewer enrichment LLM calls (prefix lives on the parent, not per child).',
    },
    parentChunkSize: { de: 'Parent-Chunk-Größe (Tokens)', en: 'Parent chunk size (tokens)' },
    parentChunkSizeHelp: {
        de: 'Token-Budget pro Parent-Chunk. Bereich 128–4096; Standard 512. Größere Parents geben dem LLM mehr Kontext pro Treffer, kosten aber mehr Tokens im finalen Prompt. 512 ist ein guter Kompromiss für die meisten Themen; in Themen mit langen Abschnitten (Verträge, Whitepapers) auf 768 oder 1024 anheben.',
        en: 'Token budget per parent chunk. Range 128–4096; default 512. Larger parents give the LLM more context per hit but cost more prompt tokens. 512 is a good balance for most topics; raise to 768 or 1024 in topics with long sections (contracts, whitepapers).',
    },
    childChunkSize: { de: 'Child-Chunk-Größe (Tokens)', en: 'Child chunk size (tokens)' },
    childChunkSizeHelp: {
        de: 'Token-Budget pro Child-Chunk (das ist die Granularität, die eingebettet und durchsucht wird). Bereich 32–512; Standard 128. Kleinere Children produzieren präzisere Embeddings (das Such-Vektor repräsentiert weniger irrelevanten Text), aber mehr Embedding-Aufrufe pro Dokument. 128 entspricht der Empfehlung aus mehreren 2025-2026-Chunking-Benchmarks.',
        en: 'Token budget per child chunk (this is the granularity that gets embedded and searched). Range 32–512; default 128. Smaller children produce tighter embeddings (the search vector represents less irrelevant text) but more embedding calls per document. 128 matches the recommendation from multiple 2025-2026 chunking benchmarks.',
    },
    doclingEnabled: { de: 'Docling-PDF-Parsing aktivieren', en: 'Enable Docling PDF parsing' },
    doclingEnabledHelp: {
        de: 'Wenn aktiviert, werden PDF-, DOCX- und PPTX-Dateien durch den Docling-Sidecar (layout-bewusst: Tabellen, Fußnoten, Überschriften) analysiert. Bei Ausfall fallback auf die jeweiligen Standard-Parser. Erfordert den Docling-Container — siehe docs/observability/docling.md.',
        en: 'When enabled, PDF, DOCX, and PPTX files are parsed by the Docling sidecar (layout-aware: tables, footnotes, headings). Falls back to the built-in parsers on failure. Requires the Docling container — see docs/observability/docling.md.',
    },
    doclingBaseUrl: { de: 'Docling-Basis-URL', en: 'Docling base URL' },
    doclingBaseUrlHelp: {
        de: 'HTTP-URL des Docling-Sidecars. Beispiel: http://docling:5001 (innerhalb von docker compose).',
        en: 'HTTP URL of the Docling sidecar. Example: http://docling:5001 (inside docker compose).',
    },
    doclingTableMode: { de: 'Docling-Tabellenmodus', en: 'Docling table mode' },
    doclingTableModeHelp: {
        de: '"accurate" (Standard, Docling-Standard) rekonstruiert verbundene Zellen und Kopfzeilen zuverlässiger; "fast" ist schneller, verliert aber Tabellenstruktur.',
        en: '"accurate" (default, Docling\'s own default) reconstructs merged cells and header rows more reliably; "fast" is quicker but loses table structure.',
    },
    doclingTableModeAccurate: { de: 'accurate (Standard)', en: 'accurate (default)' },
    doclingTableModeFast: { de: 'fast', en: 'fast' },
    doclingOcrLanguages: { de: 'OCR-Sprachen', en: 'OCR languages' },
    doclingOcrLanguagesHelp: {
        de: 'Kommaliste, Standard "de,en". Doclings Standard-OCR-Engine (RapidOCR) lädt ohne Angabe Englisch + Chinesisch — deutsche Scans bekommen dann falsche Umlaute und Wortabstände.',
        en: 'Comma list, default "de,en". Without it Docling\'s default OCR engine (RapidOCR) loads English + Chinese models — German scans get wrong umlauts and word spacing.',
    },
    doclingForceOcr: { de: 'OCR erzwingen (Textebene verwerfen)', en: 'Force OCR (discard text layer)' },
    doclingForceOcrHelp: {
        de: 'Standard: aus. Jede Seite wird per OCR gelesen und die PDF-Textebene ersetzt. Für Themen, deren Quellen überwiegend Scans sind oder deren PDFs eine kaputte Textebene haben (Zeichensalat, fehlende Leerzeichen). Verlangsamt jede Konvertierung deutlich.',
        en: 'Default: off. Every page is OCRed and the PDF text layer replaced. For topics whose sources are mostly scans or whose PDFs carry a broken text layer (garbage characters, missing spaces). Slows every conversion noticeably.',
    },
    doclingFormulaEnrichmentEnabled: { de: 'Formeln als LaTeX erkennen', en: 'Transcribe formulas to LaTeX' },
    doclingFormulaEnrichmentEnabledHelp: {
        de: 'Standard: aus. Docling liest jede Formel mit dem Modell CodeFormulaV2 als LaTeX ein; ohne diese Option landet nur der rohe PDF-Text der Formel im Chunk. Das Modell ist nicht im Docling-Image enthalten — der Sidecar braucht den Download-Schritt aus docs/observability/docling.md, sonst schlägt jede Konvertierung fehl, wird ohne Formeln wiederholt und der Worker loggt beim Start einen Fehler. Kostet auf CPU einige Sekunden pro Formel. Bestehende Quellen: Thema neu ingestieren.',
        en: 'Default: off. Docling reads every formula as LaTeX with the CodeFormulaV2 model; without it only the formula\'s raw PDF text reaches the chunk. The model is not in the Docling image — the sidecar needs the download step from docs/observability/docling.md, otherwise every conversion fails, is retried without formulas, and the worker logs an error at startup. Costs a few seconds per formula on CPU. Existing sources: re-ingest the topic.',
    },
    doclingPictureDescriptionEnabled: { de: 'Abbildungen per Vision-Modell beschreiben', en: 'Describe figures with the vision model' },
    doclingPictureDescriptionEnabledHelp: {
        de: 'Standard: aus. Docling schickt jede ausreichend große Abbildung an das Bildbeschreibungs-Modell (siehe unten); Beschreibung, gedruckte Bildunterschrift und der Text in der Abbildung landen im Chunk der jeweiligen Seite. Der Sidecar braucht DOCLING_SERVE_ENABLE_REMOTE_SERVICES=true — der Worker prüft das beim Start und loggt sonst einen Fehler. Bestehende Quellen: Thema neu ingestieren.',
        en: 'Default: off. Docling sends every sufficiently large figure to the image-description model (below); the description, the printed caption and the text inside the figure land in that page\'s chunk. The sidecar needs DOCLING_SERVE_ENABLE_REMOTE_SERVICES=true — the worker probes for it at startup and logs an error otherwise. Existing sources: re-ingest the topic.',
    },
    doclingPictureAreaThreshold: { de: 'Mindestfläche einer Abbildung (Anteil der Seite)', en: 'Minimum figure area (fraction of page)' },
    doclingPictureAreaThresholdHelp: {
        de: 'Bereich 0–1, Standard 0.05: Bilder unter 5 % der Seitenfläche (Logos, Icons, Aufzählungszeichen) werden nicht beschrieben. Logos, Signaturen, Stempel, Barcodes und QR-Codes werden unabhängig davon per Klassifikation übersprungen.',
        en: 'Range 0–1, default 0.05: images below 5% of the page area (logos, icons, bullets) are not described. Logos, signatures, stamps, barcodes and QR codes are skipped by classification regardless.',
    },
    doclingPictureDescriptionPrompt: { de: 'Prompt für die Abbildungsbeschreibung', en: 'Figure description prompt' },
    doclingPictureDescriptionPromptHelp: {
        de: 'Leer = Standard: fragt in der Sprache des Dokuments nach Typ, Inhalt und allen lesbaren Zahlen, Achsen- und Legendenbeschriftungen. Doclings eigener Standard ("Describe this image in a few sentences.") liefert englische Einzeiler ohne Werte.',
        en: 'Empty = default: asks, in the document\'s language, for the figure type, its content and every readable number, axis label and legend entry. Docling\'s own default ("Describe this image in a few sentences.") yields English one-liners without values.',
    },
    describeImageEnabled: { de: 'Bildbeschreibung aktivieren', en: 'Enable image description' },
    describeImageEnabledHelp: {
        de: 'Aktiviert den Endpunkt POST /api/describe-image. Erfordert ein bildfähiges Modell (siehe unten). Standard: aus.',
        en: 'Enables the POST /api/describe-image endpoint. Requires a vision-capable model (below). Default: off.',
    },
    describeImageModel: { de: 'Bildbeschreibungs-Modell', en: 'Image description model' },
    describeImageModelHelp: {
        de: 'Bildfähiges Modell für die Beschreibung. Leer → model_tier_fast. Das Standard-Chatmodell wird NICHT als bildfähig angenommen.',
        en: 'Vision-capable model for description. Empty → model_tier_fast. The default chat model is NOT assumed vision-capable.',
    },
    langfuseBaseUrl: { de: 'Langfuse Basis-URL', en: 'Langfuse base URL' },
    langfuseBaseUrlHelp: {
        de: 'Wenn gesetzt, blendet die Anwendung für Admins einen "Trace anzeigen"-Button neben jeder KI-Antwort ein, der direkt zur entsprechenden Langfuse-Trace führt. Beispiel: https://langfuse.example.local oder https://cloud.langfuse.com/project/abc123/traces',
        en: 'When set, the app shows admins a "View trace" button next to each AI message linking to the matching Langfuse trace. Example: https://langfuse.example.local or https://cloud.langfuse.com/project/abc123/traces',
    },
    kbStaleDays: { de: 'Schwellenwert für veraltete Inhalte (Tage)', en: 'Stale-content threshold (days)' },
    kbStaleDaysHelp: {
        de: 'Alter in Tagen, ab dem eine Quelle in der Themen-Übersicht als veraltet zählt (Ältester Inhalt / Veraltet-Anteil). Global, nicht pro Thema. Standard: 180.',
        en: 'Age in days above which a source counts as stale in the topic overview (oldest content / stale share). Global, not per topic. Default: 180.',
    },
    viewTrace: { de: 'Trace anzeigen', en: 'View trace' },
    exportAnswer: { de: 'Antwort exportieren', en: 'Export answer' },
    copyWithCitations: { de: 'Mit Quellen kopieren', en: 'Copy with citations' },
    exportMarkdown: { de: 'Als Markdown herunterladen', en: 'Download Markdown' },
    exportPdf: { de: 'Als PDF exportieren', en: 'Export PDF' },
    sourcesHeading: { de: 'Quellen', en: 'Sources' },
    answerCopied: { de: 'Antwort kopiert', en: 'Answer copied' },
    messageCopied: { de: 'Nachricht kopiert', en: 'Message copied' },
    exportFailed: { de: 'Export fehlgeschlagen', en: 'Export failed' },
    dataExplorerQueryFailed: { de: 'Die Daten konnten nicht abgefragt werden.', en: 'The data could not be queried.' },
    contextWindowSize: { de: 'Kontextfenster-Größe', en: 'Context Window Size' },
    contextWindowSizeHelp: { de: 'Anzahl der benachbarten Chunks, die zusätzlich geladen werden (Standard: 1 = ±1 Chunk). Setzen Sie 0 zum Deaktivieren.', en: 'Number of neighboring chunks loaded additionally (default: 1 = ±1 chunk). Set 0 to disable.' },
    saveSettings: { de: 'Einstellungen speichern', en: 'Save Settings' },
    // S2 (final review): Save is disabled by a JSON error in the policy /
    // tools-by-route editor, both inside the "multistep" Section, which is
    // closed by default and unmounted while closed — without this hint an
    // operator sees a dead Save button with no visible cause anywhere on
    // screen. "{{section}}" is replaced with the localized section title
    // (agentSectionMultiStep) at the call site.
    saveDisabledPolicyErrorHint: { de: 'Speichern deaktiviert: JSON-Fehler in der Sektion „{{section}}" beheben.', en: 'Save disabled: fix the JSON error(s) in the "{{section}}" section.' },

    // Site Settings Tab
    siteSettings: { de: 'Website-Einstellungen', en: 'Site Settings' },
    namesSection: { de: 'Namen', en: 'Names' },
    institutionNameLabel: { de: 'Institutionsname', en: 'Institution name' },
    institutionNameHelp: { de: 'Der erste Teil des App-Namens, vor dem Badge im Logo (JLU, TUM …): auch im Titel des Browser-Tabs und {{institution_name}} in Rollen-Prompts. Leer = Wert aus der Server-Konfiguration.', en: 'The first part of the app name, before the badge in the logo (JLU, TUM …): also in the browser tab title and {{institution_name}} in role prompts. Blank = the value from the server configuration.' },
    systemNameLabel: { de: 'Systemname', en: 'System name' },
    systemNameHelp: { de: 'Der zweite Teil des App-Namens, im Badge des Logos (RAG, Wissen …): auch im Titel des Browser-Tabs und {{system_name}} in Rollen-Prompts. Leer = Wert aus der Server-Konfiguration.', en: 'The second part of the app name, in the logo’s badge (RAG, Wissen …): also in the browser tab title and {{system_name}} in role prompts. Blank = the value from the server configuration.' },
    assistantNameLabel: { de: 'Assistentenname', en: 'Assistant name' },
    assistantNameHelp: { de: 'Der Name, mit dem sich der Assistent vorstellt: {{assistant_name}} in Rollen-Prompts. Leer = Standard.', en: 'The name the assistant introduces itself with: {{assistant_name}} in role prompts. Blank = default.' },
    // System notice (site_config system_notice_*): admin section + the shell's banner.
    systemNotice: { de: 'Systemmeldung', en: 'System notice' },
    systemNoticeIntro: { de: 'Hinweis, der allen Nutzern auf jeder Seite angezeigt wird.', en: 'A notice every user sees on every page.' },
    systemNoticeEnabled: { de: 'Systemmeldung anzeigen', en: 'Show system notice' },
    systemNoticeEnabledOn: { de: 'Aktiv – erscheint nach dem Speichern für alle Nutzer auf jeder Seite.', en: 'On – after saving, every user sees it on every page.' },
    systemNoticeEnabledOff: { de: 'Aus – nach dem Speichern sieht niemand die Meldung.', en: 'Off – after saving, nobody sees the notice.' },
    systemNoticeEdit: { de: 'Meldung bearbeiten', en: 'Edit notice' },
    systemNoticeOptional: { de: '(optional)', en: '(optional)' },
    systemNoticeTitle: { de: 'Titel', en: 'Title' },
    systemNoticeTitleHelp: { de: 'Der Titel steht fett vor dem Meldungstext. Eine Vorlage füllt das ganze Formular aus – veröffentlicht wird erst mit „Anzeigen" und Speichern.', en: 'The title is shown in bold before the message. A template fills in the whole form – nothing is published until the notice is switched on and saved.' },
    systemNoticeTitlePlaceholder: { de: 'z. B. Hohe Auslastung', en: 'e.g. High load' },
    systemNoticeText: { de: 'Meldungstext', en: 'Message' },
    systemNoticeTextPlaceholder: { de: 'z. B. Das Feature befindet sich gerade noch im Testbetrieb.', en: 'e.g. This feature is still in test operation.' },
    systemNoticeTone: { de: 'Art der Meldung', en: 'Type' },
    systemNoticeToneHelp: { de: 'Bestimmt Farbe und Symbol der Meldung.', en: 'Sets the colour and icon of the notice.' },
    systemNoticeToneNeutral: { de: 'Neutral', en: 'Neutral' },
    systemNoticeToneInfo: { de: 'Information', en: 'Information' },
    systemNoticeToneWarning: { de: 'Warnung', en: 'Warning' },
    systemNoticeToneError: { de: 'Störung', en: 'Disruption' },
    systemNoticePlacement: { de: 'Platzierung', en: 'Placement' },
    systemNoticePlacementBanner: { de: 'Balken oben', en: 'Bar at the top' },
    systemNoticePlacementBannerHelp: { de: 'Über der ganzen App', en: 'Above the whole app' },
    systemNoticePlacementInline: { de: 'Im Inhalt', en: 'In the content' },
    systemNoticePlacementInlineHelp: { de: 'Oben im Inhaltsbereich', en: 'At the top of the content area' },
    systemNoticePlacementToast: { de: 'Toast', en: 'Toast' },
    systemNoticePlacementToastHelp: { de: 'Oben rechts, schwebend', en: 'Floating, top right' },
    systemNoticeDismissible: { de: 'Schließbar', en: 'Can be closed' },
    systemNoticeDismissibleHelp: { de: 'Nutzer können die Meldung ausblenden. Sie bleibt im jeweiligen Browser ausgeblendet, bis die Meldung geändert wird.', en: 'Users can hide the notice. It stays hidden in that browser until the notice is changed.' },
    systemNoticeLink: { de: 'Link', en: 'Link' },
    systemNoticeLinkUrl: { de: 'Adresse', en: 'Address' },
    systemNoticeLinkUrlHelp: { de: 'Eine https-Adresse, eine E-Mail-Adresse (mailto:…) oder ein Pfad in der App, z. B. /kb/…', en: 'An https address, an email address (mailto:…) or a path in the app, e.g. /kb/…' },
    systemNoticeLinkUrlInvalid: { de: 'Nur http(s)-Adressen, mailto: mit einer E-Mail-Adresse oder Pfade, die mit / beginnen.', en: 'Only http(s) addresses, mailto: with one email address, or paths starting with /.' },
    systemNoticeLinkLabel: { de: 'Linktext', en: 'Link text' },
    systemNoticeLinkDefault: { de: 'Mehr erfahren', en: 'Learn more' },
    systemNoticePreview: { de: 'Vorschau', en: 'Preview' },
    systemNoticePreviewEmpty: { de: 'Gib einen Meldungstext ein, um die Vorschau zu sehen.', en: 'Enter a message to see the preview.' },
    systemNoticePreviewShown: { de: 'Wird angezeigt', en: 'Shown' },
    systemNoticePreviewOff: { de: 'Ausgeschaltet', en: 'Switched off' },
    systemNoticePositionBanner: { de: 'Position: Balken über der ganzen App.', en: 'Position: a bar above the whole app.' },
    systemNoticePositionInline: { de: 'Position: kleine Meldung oben im Inhaltsbereich.', en: 'Position: a small message at the top of the content area.' },
    systemNoticePositionToast: { de: 'Position: schwebende Meldung oben rechts.', en: 'Position: a floating message at the top right.' },
    systemNoticeSaveHint: { de: 'Änderungen werden erst nach dem Speichern für Nutzer sichtbar.', en: 'Users see changes only after saving.' },
    systemNoticeDismiss: { de: 'Meldung schließen', en: 'Close notice' },
    appUpdateTitle: { de: 'Neue Version verfügbar', en: 'New version available' },
    appUpdateText: { de: 'Lade die Seite neu, um sie zu verwenden.', en: 'Reload the page to use it.' },
    appUpdateReload: { de: 'Neu laden', en: 'Reload' },
    systemNoticeTemplate: { de: 'Vorlage', en: 'Template' },
    systemNoticeTemplatePick: { de: 'Vorlage wählen …', en: 'Choose a template …' },
    systemNoticeTemplatesEmpty: { de: 'Keine Vorlagen gespeichert.', en: 'No templates saved.' },
    systemNoticeTemplateDelete: { de: 'Vorlage „{{name}}" löschen', en: 'Delete template "{{name}}"' },
    systemNoticeTemplateDeleteConfirm: { de: 'Vorlage „{{name}}" löschen?', en: 'Delete template "{{name}}"?' },
    systemNoticeTemplateName: { de: 'Aktuelle Meldung als Vorlage speichern', en: 'Save the current notice as a template' },
    systemNoticeTemplateNamePlaceholder: { de: 'Name der Vorlage', en: 'Template name' },
    systemNoticeTemplateSave: { de: 'Vorlage speichern', en: 'Save template' },
    systemNoticeTemplateSaveShort: { de: 'Speichern', en: 'Save' },
    systemNoticeTemplateReplaces: { de: 'Ersetzt die Vorlage mit diesem Namen.', en: 'Replaces the template with this name.' },
    systemNoticeTemplatesLimit: { de: 'Höchstens 20 Vorlagen – lösche zuerst eine.', en: 'At most 20 templates – delete one first.' },
    systemNoticeTemplatesSaved: { de: 'Vorlagen gespeichert', en: 'Templates saved' },
    // chatFooter already defined in Chat Area section
    // examplePromptsLabel already defined in Global Knowledge Bases section

    // Global KBs Tab
    noGlobalKbs: { de: 'Noch keine globalen Themen erstellt.', en: 'No global topics created yet.' },
    // create already defined in API Keys section
    edit: { de: 'Bearbeiten', en: 'Edit' },
    // loading already defined in API Keys section

    // Public KBs admin tab (visibility, auto-subscribe, unpublish, categories)
    unpublishKb: { de: 'Zurücknehmen', en: 'Make private' },
    unpublishTitle: { de: 'Thema zurücknehmen', en: 'Make topic private' },
    unpublishOwnerLabel: { de: 'Neuer Eigentümer', en: 'New owner' },
    unpublishNoCandidates: { de: 'Es gibt keine Thema-Admins — Sie werden Eigentümer.', en: 'There are no topic admins — you will become the owner.' },
    unpublishSubscriberWarning: { de: '{count} Abonnenten verlieren den Zugriff.', en: '{count} subscribers will lose access.' },
    unpublishImpactLoadError: { de: 'Fehler beim Laden der Auswirkungen', en: 'Error loading the impact' },
    unpublishError: { de: 'Fehler beim Zurücknehmen des Themas', en: 'Error making the topic private' },
    autoSubscribeBadge: { de: 'In allen Übersichten', en: "In everyone's overview" },
    autoSubscribe: { de: 'In allen Übersichten anzeigen', en: "Show in everyone's overview" },
    autoSubscribeError: { de: 'Fehler beim Aktualisieren der Einstellung', en: 'Error updating the setting' },
    categories: { de: 'Kategorien', en: 'Categories' },
    noCategories: { de: 'Noch keine Kategorien erstellt.', en: 'No categories created yet.' },
    categoryNamePrompt: { de: 'Name der Kategorie', en: 'Category name' },
    categoryColor: { de: 'Farbe', en: 'Colour' },
    categoryColorChange: { de: '{name}: Farbe ändern', en: '{name}: change colour' },
    categoryDeleteConfirm: { de: 'Kategorie löschen? Zuordnungen gehen verloren.', en: 'Delete this category? Assignments will be lost.' },
    categorySaveError: { de: 'Fehler beim Speichern der Kategorie', en: 'Error saving the category' },
    categoryDeleteError: { de: 'Fehler beim Löschen der Kategorie', en: 'Error deleting the category' },
    categoriesAssignError: { de: 'Fehler beim Zuordnen der Kategorien', en: 'Error assigning categories' },
    categoriesLoadError: { de: 'Kategorien konnten nicht geladen werden — Zuordnung deaktiviert, um nichts zu überschreiben.', en: 'Could not load categories — assignment disabled to avoid overwriting them.' },
    categoryAssigned: { de: 'Zugeordnet: {name}', en: 'Assigned: {name}' },
    categoryNotAssigned: { de: 'Nicht zugeordnet: {name}', en: 'Not assigned: {name}' },
    categoriesNoneAssigned: { de: 'Keine Kategorie zugeordnet', en: 'No category assigned' },

    // Re-embed
    reembedAllTitle: { de: 'Alle Quellen neu einbetten', en: 'Re-embed All Sources' },
    reembedAllDesc: { de: 'Re-Embedding-Jobs für alle Quellen in allen Themen einreihen. Verwenden Sie dies nach der Migration der Vektordatenbank.', en: 'Queue re-embedding jobs for every source across all topics. Use after migrating the vector database.' },
    reembedAllButton: { de: 'Alle neu einbetten', en: 'Re-embed All' },
    reembedQueuing: { de: 'Jobs werden eingereiht...', en: 'Queuing jobs...' },
    reembedQueued: { de: '{count} Job(s) erfolgreich eingereiht.', en: '{count} job(s) queued successfully.' },

    // Eval Tab
    evalRunner: { de: 'Evaluation-Runner', en: 'Evaluation Runner' },
    evalRunnerDesc: { de: 'Golden-Set-Evaluationen auslösen und Durchläufe vergleichen.', en: 'Trigger golden-set evaluations and compare runs over time.' },
    evalKickOff: { de: 'Evaluation starten', en: 'Run eval' },
    evalKickingOff: { de: 'Wird gestartet…', en: 'Starting…' },
    evalKickedOff: { de: 'Evaluation eingereiht.', en: 'Eval run queued.' },
    evalKickOffFailed: { de: 'Starten der Evaluation fehlgeschlagen.', en: 'Failed to start eval run.' },
    evalLabel: { de: 'Label', en: 'Label' },
    evalLabelPlaceholder: { de: 'z. B. Baseline, vor CRAG-Änderung', en: 'e.g. baseline, before CRAG tweak' },
    evalKbId: { de: 'Themen-ID', en: 'Topic ID' },
    evalKbIdPlaceholder: { de: 'UUID, leer = Standard aus Site-Config', en: 'UUID, empty = use default from site config' },
    evalGoldenPath: { de: 'Pfad zum Golden-Set', en: 'Golden set path' },
    evalTopK: { de: 'Top-k', en: 'Top-k' },
    evalJudge: { de: 'Judge-Modus', en: 'Judge mode' },
    evalJudgeWarning: { de: 'Judge-Modus verlängert die Laufzeit um ~3× (~35 Min bei 89 Fragen mit Gemma-Modellen).', en: 'Judge mode adds ~3× wall time (~35 min on 89 questions with Gemma-class models).' },
    evalInFlight: { de: 'Ein Durchlauf läuft — neue Durchläufe werden eingereiht.', en: 'A run is in flight — new runs will queue.' },
    evalHistory: { de: 'Durchlauf-Historie', en: 'Run history' },
    evalFilterAll: { de: 'Alle', en: 'All' },
    evalStatus: { de: 'Status', en: 'Status' },
    evalStatusQueued: { de: 'eingereiht', en: 'queued' },
    evalStatusRunning: { de: 'läuft', en: 'running' },
    evalStatusCompleted: { de: 'abgeschlossen', en: 'completed' },
    evalStatusFailed: { de: 'fehlgeschlagen', en: 'failed' },
    evalStarted: { de: 'Gestartet', en: 'Started' },
    evalDuration: { de: 'Dauer', en: 'Duration' },
    evalKbName: { de: 'Thema', en: 'Topic' },
    evalTeam: { de: 'Team', en: 'Team' },
    evalRecallPerRoute: { de: 'Recall je Route', en: 'Recall per route' },
    evalActions: { de: 'Aktionen', en: 'Actions' },
    evalNoRuns: { de: 'Noch keine Durchläufe. Starten Sie einen oben.', en: 'No eval runs yet. Trigger the first one above.' },
    evalNoLabel: { de: 'kein Label', en: 'no label' },
    evalExportSingle: { de: 'Run-Markdown kopieren', en: 'Copy run markdown' },
    evalExportMarkdown: { de: 'Markdown kopieren', en: 'Copy markdown' },
    evalDownloadMarkdown: { de: '.md herunterladen', en: 'Download .md' },
    evalCompareWith: { de: 'Vergleichen mit…', en: 'Compare with…' },
    evalPickRun: { de: 'Run wählen…', en: 'Pick run…' },
    evalCompare: { de: 'Durchlaufsvergleich', en: 'Run comparison' },
    evalRunCompare: { de: 'Delta berechnen', en: 'Compute delta' },
    evalCopied: { de: 'In Zwischenablage kopiert.', en: 'Copied to clipboard.' },
    evalDownloaded: { de: 'Heruntergeladen.', en: 'Downloaded.' },
    evalDeleted: { de: 'Durchlauf gelöscht.', en: 'Run deleted.' },
    evalDeleteFailed: { de: 'Löschen fehlgeschlagen.', en: 'Failed to delete run.' },
    evalConfirmDelete: { de: 'Diesen Durchlauf endgültig löschen?', en: 'Delete this run permanently?' },
    evalCannotDeleteRunning: { de: 'Laufender Durchlauf kann nicht gelöscht werden. Abwarten bis fertig oder fehlgeschlagen.', en: 'Cannot delete a running run. Wait for it to finish or fail.' },
    evalSelectBothRuns: { de: 'Zwei Durchläufe zum Vergleich auswählen.', en: 'Select two runs to compare.' },
    evalCompareFailed: { de: 'Vergleich fehlgeschlagen.', en: 'Comparison failed.' },
    evalExportFailed: { de: 'Export fehlgeschlagen.', en: 'Export failed.' },
    evalFetchFailed: { de: 'Laden der Durchläufe fehlgeschlagen.', en: 'Failed to load runs.' },
    evalRefresh: { de: 'Aktualisieren', en: 'Refresh' },
    evalGoldenSets: { de: 'Golden-Sets', en: 'Golden sets' },
    evalGoldenSetsDesc: { de: 'JSONL-Fixtures hochladen und pro Durchlauf auswählen.', en: 'Upload JSONL fixtures and pick one per run.' },
    evalGoldenSetsEmpty: { de: 'Noch keine Golden-Sets. Oben hochladen.', en: 'No golden sets yet. Upload one below.' },
    evalGoldenSetUpload: { de: 'Hochladen', en: 'Upload' },
    evalGoldenSetName: { de: 'Name', en: 'Name' },
    evalGoldenSetDescription: { de: 'Beschreibung (optional)', en: 'Description (optional)' },
    evalGoldenSetHash: { de: 'Hash', en: 'Hash' },
    evalSchedule: { de: 'Zeitplan', en: 'Schedule' },
    evalNextRun: { de: 'Nächster Lauf', en: 'Next run' },
    evalScheduleUpdateFailed: { de: 'Zeitplan konnte nicht gespeichert werden', en: 'Failed to save schedule' },
    evalRegressionRecallPP: { de: 'Regressions-Schwelle Recall (Prozentpunkte)', en: 'Regression threshold recall (pp)' },
    evalRegressionMrrPP: { de: 'Regressions-Schwelle MRR (Prozentpunkte)', en: 'Regression threshold MRR (pp)' },
    agentSectionEvalSchedule: { de: 'Geplante Evaluationen', en: 'Scheduled evaluations' },
    evalGoldenSet: { de: 'Golden-Set', en: 'Golden set' },
    evalPickGoldenSet: { de: 'Golden-Set auswählen…', en: 'Pick a golden set…' },
    evalQuestions: { de: 'Fragen', en: 'questions' },
    evalQuestionCount: { de: 'Fragen', en: 'Questions' },
    evalGoldenSetUploaded: { de: 'Golden-Set hochgeladen.', en: 'Golden set uploaded.' },
    evalGoldenSetUploadFailed: { de: 'Hochladen fehlgeschlagen.', en: 'Upload failed.' },
    evalGoldenSetMissingFields: { de: 'Name und Datei erforderlich.', en: 'Name and file are required.' },
    evalGoldenSetDeleted: { de: 'Golden-Set gelöscht.', en: 'Golden set deleted.' },
    evalGoldenSetDeleteFailed: { de: 'Löschen fehlgeschlagen.', en: 'Delete failed.' },
    evalGoldenSetConfirmDelete: { de: 'Golden-Set löschen', en: 'Delete golden set' },
    evalGoldenSetsFetchFailed: { de: 'Laden der Golden-Sets fehlgeschlagen.', en: 'Failed to load golden sets.' },
    evalSelectGoldenSet: { de: 'Zuerst ein Golden-Set auswählen.', en: 'Select a golden set first.' },
    evalGenerateTitle: { de: 'Aus Korpus generieren', en: 'Generate from corpus' },
    evalGenerateHint: { de: 'Erzeugt einen Entwurf zur manuellen Kuratierung. Danach herunterladen, prüfen und erneut hochladen.', en: 'Produces a draft for manual curation. Download, review, then re-upload.' },
    evalGenName: { de: 'Name des Golden-Sets', en: 'Golden set name' },
    // Accessible name for the de/en select in "generate from corpus" — that
    // control had no label at all before the design-system migration (KI-692).
    evalGenLang: { de: 'Sprache', en: 'Language' },
    evalGenLookup: { de: 'Lookup-Fragen', en: 'Lookup questions' },
    evalGenComplex: { de: 'Komplexe Fragen', en: 'Complex questions' },
    evalGenEnumeration: { de: 'Aufzählungsfragen', en: 'Enumeration questions' },
    evalGenMultiHop: { de: 'Multi-Hop-Fragen', en: 'Multi-hop questions' },
    evalGenButton: { de: 'Generieren', en: 'Generate' },
    evalGenQueued: { de: 'Generierung gestartet…', en: 'Generation started…' },
    evalGenRunning: { de: 'Generierung läuft…', en: 'Generation running…' },
    evalGenFailed: { de: 'Generierung fehlgeschlagen', en: 'Generation failed' },
    evalGenDraftBadge: { de: 'Entwurf', en: 'draft' },
    evalDownload: { de: 'Herunterladen', en: 'Download' },
    prev: { de: 'Zurück', en: 'Previous' },
    next: { de: 'Weiter', en: 'Next' },

    // eval run table (Wave 6)
    evalScore: { de: 'Score', en: 'Score' },

    // orchestrator policy + tools by route (Wave 6)
    chatOrchestratorPolicy: { de: 'Orchestrator-Policy', en: 'Orchestrator policy' },
    chatOrchestratorPolicyHelp: {
        de: 'Geordnete Regeln {when, orchestrator, mode} als JSON-Liste, ausgewertet NACH Vergleich/Team/Tabellen-Routing (diese gewinnen immer zuerst, eine Regel kann sie nie überstimmen) und VOR der Flag-Rangfolge. force wählt den Orchestrator auch bei ausgeschaltetem Flag; prefer nur bei eingeschaltetem Flag — ist das Flag aus, fällt die Regel auf die Rangfolge zurück (Vorschau: „→ Rangfolge (Flag aus)"). Leer = unveränderte Rangfolge.',
        en: 'Ordered rules {when, orchestrator, mode} as a JSON list, evaluated AFTER comparison/team/corpus-table routing (those always win first — a rule can never override them) and BEFORE the flag ladder. force selects the orchestrator even with its flag off; prefer only when that flag is already on — with the flag off, the rule falls through to the ladder instead (shown in the preview as "→ ladder (flag off)"). Empty = the ladder is unchanged.',
    },
    chatOrchestratorPolicyPreview: { de: 'Policy-Vorschau', en: 'Policy preview' },
    chatOrchestratorPolicyNoRule: { de: '— (Rangfolge)', en: '— (ladder)' },
    chatOrchestratorPolicyFlagOff: { de: '→ Rangfolge (Flag aus)', en: '→ ladder (flag off)' },
    chatAnswerToolsByRoute: { de: 'Antwort-Tools pro Route', en: 'Answer tools by route' },
    chatAnswerToolsByRouteHelp: {
        de: 'JSON-Objekt Route → erlaubte Antwort-Werkzeuge. Fehlende Route = keine Einschränkung; leere Liste (oder null) = keine Werkzeuge auf dieser Route. Ausnahme: Eine Anfrage ohne erkannten Query-Type (z. B. eine Umformulierungs-Folgefrage) gilt als voll eingeschränkt, sobald IRGENDEINE Route konfiguriert ist — auch eine, die selbst nicht genannt wird. Komponiert strukturell mit der Agenten-Allowlist (restriktivste gewinnt), sofern beide denselben Dispatcher betreffen.',
        en: 'JSON object mapping route → allowed answer tools. A missing route means no restriction; an empty list (or null) means no tools on that route. Exception: a turn with no classified query type (e.g. a reformat follow-up) is treated as FULLY restricted the moment ANY route is configured — even one it does not itself name. Composes structurally with the agent allowlist (most restrictive wins) wherever both apply to the same dispatcher.',
    },
    policyPreviewLookup: { de: 'lookup', en: 'lookup' },
    policyPreviewEnumeration: { de: 'enumeration', en: 'enumeration' },
    policyPreviewComplex: { de: 'complex_reasoning', en: 'complex_reasoning' },
    policyPreviewGlobalSynthesis: { de: 'complex_reasoning + global_synthesis', en: 'complex_reasoning + global_synthesis' },

    // ---------------------------------------------------------------
    // Wave-2 Task 6: BM25 scoring mode (ts_rank | bm25)
    // ---------------------------------------------------------------
    bm25ScoringMode: { de: 'BM25-Modus', en: 'BM25 scoring mode' },
    bm25ScoringModeTsRank: { de: 'ts_rank (Standard)', en: 'ts_rank (default)' },
    bm25ScoringModeBM25: { de: 'bm25 (echtes BM25)', en: 'bm25 (real BM25)' },
    bm25ScoringModeHelp: {
        de: 'ts_rank = bisheriges Postgres-Ranking (nur Termfrequenz, kein IDF). bm25 = echtes BM25 (IDF + Längennormalisierung aus den bm25_*_stats-Tabellen, die der Worker alle 15 Minuten nachführt). Fällt pro Anfrage auf ts_rank zurück, solange ein Thema noch keine Statistik hat. Nach dem Umschalten query_cache_schema_version anheben, damit gecachte Treffer aus dem alten Modus nicht weiterserviert werden.',
        en: 'ts_rank = the existing Postgres ranking (term frequency only, no IDF). bm25 = real BM25 (IDF + document-length normalisation from the bm25_*_stats tables the worker refreshes every 15 minutes). Falls back to ts_rank per query while a topic has no stats yet. Bump query_cache_schema_version after flipping this so cached hits from the old mode stop being served.',
    },
    bm25K1: { de: 'BM25 k1', en: 'BM25 k1' },
    bm25K1Help: {
        de: 'Termfrequenz-Sättigung im echten BM25-Modus — höhere Werte lassen die Termfrequenz länger ins Gewicht fallen, bevor sie sättigt. Standard 1,2 (Standardwert aus der Literatur). Bereich 0,5–3,0. Wirkt nur, wenn der BM25-Modus auf "bm25" steht.',
        en: 'Term-frequency saturation in real BM25 mode — higher values let term frequency keep mattering longer before it saturates. Default 1.2 (the standard literature operating point). Range 0.5–3.0. Only effective when the BM25 scoring mode is "bm25".',
    },
    bm25B: { de: 'BM25 b', en: 'BM25 b' },
    bm25BHelp: {
        de: 'Längennormalisierung im echten BM25-Modus (0 = keine, 1 = volle Normalisierung nach Dokumentlänge). Standard 0,75 (Standardwert aus der Literatur). Bereich 0–1. Wirkt nur, wenn der BM25-Modus auf "bm25" steht.',
        en: 'Document-length normalisation in real BM25 mode (0 = none, 1 = full normalisation by document length). Default 0.75 (the standard literature operating point). Range 0–1. Only effective when the BM25 scoring mode is "bm25".',
    },

    // ---------------------------------------------------------------
    // T0-4 Per-query-type query cache thresholds
    // ---------------------------------------------------------------
    queryCacheSimilarityThresholdLookup: { de: 'Query-Cache: Schwelle für Lookup', en: 'Query cache: threshold for lookup' },
    queryCacheSimilarityThresholdLookupHelp: {
        de: 'Per-Query-Type-Override für den Cache-Hit-Schwellwert bei Lookup-Anfragen. Lookups sind paraphrase-tolerant (gleiche Antwort für ähnliche Formulierungen), daher hier ein loserer Wert wie 0.92 sinnvoll. Leer oder 0 = vom globalen `query_cache_similarity_threshold` erben. Bereich (0, 1].',
        en: 'Per-query-type override for the cache-hit threshold on lookup queries. Lookups are paraphrase-tolerant (the same answer for similar wordings), so a looser value like 0.92 is appropriate. Empty or 0 = inherit the global `query_cache_similarity_threshold`. Range (0, 1].',
    },
    queryCacheSimilarityThresholdEnumeration: { de: 'Query-Cache: Schwelle für Aufzählungen', en: 'Query cache: threshold for enumeration' },
    queryCacheSimilarityThresholdEnumerationHelp: {
        de: 'Per-Query-Type-Override für Aufzählungs-Anfragen. Mittlerer Wert (~0.94) ist üblich — Aufzählungs-Antworten sind reproduzierbar, aber kleine Phrasen-Variationen können Mengen verändern ("alle Projekte" vs. "AI-Projekte"). Leer oder 0 = erben. Bereich (0, 1].',
        en: 'Per-query-type override for enumeration queries. A middle value (~0.94) is typical — enumeration answers reproduce reliably, but small phrasing changes can shift sets ("all projects" vs. "AI projects"). Empty or 0 = inherit. Range (0, 1].',
    },
    queryCacheSimilarityThresholdComplexReasoning: { de: 'Query-Cache: Schwelle für komplexes Reasoning', en: 'Query cache: threshold for complex reasoning' },
    queryCacheSimilarityThresholdComplexReasoningHelp: {
        de: 'Per-Query-Type-Override für komplexe Reasoning-Anfragen. Diese sind paraphrase-empfindlich: kleine Umformulierungen können die richtige Antwort umkehren, also strenger setzen (~0.98). Leer oder 0 = erben. Bereich (0, 1].',
        en: 'Per-query-type override for complex-reasoning queries. These are paraphrase-sensitive: small rephrasings can flip the correct answer, so set tighter (~0.98). Empty or 0 = inherit. Range (0, 1].',
    },

    // ---------------------------------------------------------------
    // T1-1 Sub-question query decomposition (DecomposeRAG)
    // ---------------------------------------------------------------
    queryDecomposeEnabled: { de: 'Sub-Frage-Decomposition (DecomposeRAG)', en: 'Sub-question decomposition (DecomposeRAG)' },
    queryDecomposeEnabledHelp: {
        de: 'Wenn aktiviert UND die Frage als complex_reasoning klassifiziert ist: ein zusätzlicher Fast-Tier-LLM-Aufruf zerlegt sie in 2-4 unabhängige Teilfragen, deren Retrievals via SubQueries-Pfad in den RRF-Pool fließen. Orthogonal zu MultiQuery (Paraphrasen): Decomposition produziert semantisch UNTERSCHIEDLICHE Teilfragen. Plan-Execute führt eigene Decomposition durch und wird durch diesen Schalter nicht beeinflusst (der Standard-Fallback-Pfad ist primärer Nutznießer). Standard: aus.',
        en: 'When on AND the query classifies as complex_reasoning: one extra fast-tier LLM call decomposes it into 2-4 standalone sub-questions whose retrievals fold into the RRF pool via the SubQueries path. Orthogonal to MultiQuery (paraphrases): decomposition produces semantically DIFFERENT sub-questions. Plan-Execute runs its own decomposition and is unaffected by this toggle (the standard fallback path is the primary beneficiary). Default: off.',
    },
    queryDecomposeModel: { de: 'Decomposition: Modell-Override', en: 'Decomposition: model override' },
    queryDecomposeModelHelp: {
        de: 'LLM für die Sub-Frage-Decomposition. Leer = Fast-Tier-Resolver (per-task → model_tier_fast → Chat-Modell des Themas). Aufgabe ist Structured-Output (2-4 Strings), keine Reasoning — ein kleines schnelles Modell genügt.',
        en: 'LLM used for sub-question decomposition. Empty = fast-tier resolver (per-task → model_tier_fast → the topic’s chat model). The task is structured output (2-4 strings), not reasoning — a small fast model does well.',
    },

    // ---------------------------------------------------------------
    // T1-2 / T1-3 Long-term memory ANN recall + conflict resolution
    // ---------------------------------------------------------------
    chatLongmemRecallSemantic: { de: 'ANN-basiertes Memory-Recall (semantisch)', en: 'ANN-based memory recall (semantic)' },
    chatLongmemRecallSemanticHelp: {
        de: 'Wenn aktiviert: (a) jedes extrahierte Fakt wird beim Insert embedded und in user_memory.embedding gespeichert; (b) Recall verwendet HNSW-ANN über die User-Query (Cosinus-Ähnlichkeit × Salience × Recency × Access). Macht Memories für inhaltlich ähnliche Anfragen wieder findbar, auch wenn Salience längst zerfallen ist. VORAUSSETZUNG: user_memory.embedding-Spalte muss zur Embedder-Dim des Deployments passen — der aktuelle Schema-Wert ist 1536 (Migration 0045). Bei Dim-Mismatch fällt Insert auf Zero-Vector zurück und Recall fällt auf die v1 Recency-Formel zurück (eine Warnung wird einmalig geloggt). Standard: aus.',
        en: 'When on: (a) each extracted fact is embedded at insert time and stored on user_memory.embedding; (b) Recall uses HNSW ANN over the user query (cosine × salience × recency × access). Surfaces memories for content-similar queries even when salience has decayed. PREREQUISITE: the user_memory.embedding column dim must match the deployment\'s embedder — the current schema value is 1536 (migration 0045). On dim mismatch Insert falls back to the zero-vector placeholder and Recall falls back to v1 recency-only formula (a warning logs once). Default: off.',
    },
    chatLongmemConflictResolution: { de: 'Konflikt-Auflösung (Mem0-Pattern)', en: 'Conflict resolution (Mem0 pattern)' },
    chatLongmemConflictResolutionHelp: {
        de: 'Wenn aktiviert UND ANN-Recall aktiv ist: vor jedem Insert sucht der Handler die n nächsten Memories des Users; ein Fast-Tier-LLM klassifiziert {create_new, supersede, skip_redundant}. Supersede setzt superseded_by der alten Zeile auf die neue ID (alte Fakten verschwinden aus Recall). Ohne aktives ANN-Recall ein No-Op (kein Kandidaten-Lookup möglich). Kosten: ein zusätzlicher LLM-Call pro neu extrahiertes Fakt oberhalb von min_salience. Standard: aus.',
        en: 'When on AND ANN recall is enabled: before each insert the handler searches the user\'s n nearest memories; a fast-tier LLM classifies {create_new, supersede, skip_redundant}. Supersede flips the older row\'s superseded_by to the new id (old facts stop surfacing). No-op when ANN recall is off (no candidate lookup possible). Cost: one extra LLM call per newly-extracted fact above min_salience. Default: off.',
    },
    chatLongmemConflictModel: { de: 'Konflikt-Klassifikator: Modell-Override', en: 'Conflict classifier: model override' },
    chatLongmemConflictModelHelp: {
        de: 'LLM für den Konflikt-Klassifikator. Leer = Fast-Tier-Resolver (per-task → model_tier_fast → Chat-Modell des Themas). Aufgabe ist Structured-Output (ein JSON-Verdict), kein Reasoning.',
        en: 'LLM used for the conflict classifier. Empty = fast-tier resolver (per-task → model_tier_fast → the topic’s chat model). The task is structured output (one JSON verdict), not reasoning.',
    },
    chatLongmemConflictCandidates: { de: 'Konflikt-Kandidatenpool-Größe', en: 'Conflict candidate pool size' },
    chatLongmemConflictCandidatesHelp: {
        de: 'Anzahl der nächsten Memories, die der Klassifikator pro Fakt sieht. Bereich [1, 10]; Default 3. Höhere Werte geben dem LLM mehr Kontext, blähen aber Token-Kosten pro Insert auf. ANN filtert bereits auf die ähnlichsten Matches, daher reichen meist 3.',
        en: 'Number of nearest memories the classifier sees per fact. Range [1, 10]; default 3. Higher values give the LLM more context but inflate per-insert token cost. ANN already filters to the nearest matches, so 3 is usually enough.',
    },

    // ---------------------------------------------------------------
    // Graph-routing chunk injection (existing flags, previously unsurfaced)
    // ---------------------------------------------------------------
    chatGraphRoutingInjectChunks: { de: 'Graph-Routing: Subgraph-Chunks injizieren', en: 'Graph routing: inject subgraph chunks' },
    chatGraphRoutingInjectChunksHelp: {
        de: 'Wenn aktiviert UND chat_graph_routing_enabled feuert: die per Modus (siehe unten) ermittelten Subgraph-Chunks werden in den RRF-Kandidatenpool eingespeist (Vector + BM25 + SubQueries + Subgraph). Standard: aus — flippt man chat_graph_routing_enabled alleine, bleibt es diagnostisch (nur Trajectory-Event). Erst dieser Schalter macht aus dem Routing einen Retrieval-Effekt.',
        en: 'When on AND chat_graph_routing_enabled fired: subgraph chunks resolved via the mode below are folded into the RRF candidate pool (vector + BM25 + sub-queries + subgraph). Default: off — flipping chat_graph_routing_enabled alone keeps it diagnostic (trajectory event only). This sub-flag is what turns routing into a retrieval effect.',
    },
    chatGraphRoutingMaxChunks: { de: 'Graph-Routing: max. Chunks pro Turn', en: 'Graph routing: max chunks per turn' },
    chatGraphRoutingMaxChunksHelp: {
        de: 'Obergrenze für die Anzahl der subgraph-Chunks, die pro Chat-Turn in den RRF-Pool fließen. Bereich [1, 50]; Default 15. Höhere Werte können den BM25/Vector-Signal verwässern. Subgraph-Tiefe 1 liefert typischerweise 5-20 Chunks pro Top-Entity.',
        en: 'Upper bound on the number of subgraph chunks folded into the RRF pool per chat turn. Range [1, 50]; default 15. Higher values can dilute the BM25/vector signal. Depth-1 subgraph typically yields 5-20 chunks per top entity.',
    },

    // ---------------------------------------------------------------
    // T1-4 / T1-5 Graph traversal mode (PPR + PathRAG)
    // ---------------------------------------------------------------
    chatGraphRoutingPathMode: { de: 'Graph-Routing: Traversal-Modus', en: 'Graph routing: traversal mode' },
    chatGraphRoutingPathModeHelp: {
        de: 'Algorithmus, der den injizierten Chunk-Pool füllt. "neighbors" (Default): depth-1 BFS — Chunks aus den direkten Nachbarn der getroffenen Entity. "ppr" (T1-4): Personalized PageRank, gesetzt aus allen getroffenen Entities — surfaced strukturell relevante Knoten, die mehrere Hops entfernt sind (HippoRAG 2). "paths" (T1-5): relationale Pfade zwischen Entity-Paaren — am besten für "wie hängen X und Y zusammen"-Fragen; bei nur einer Entity fällt auf "neighbors" zurück.',
        en: 'Algorithm that fills the injected chunk pool. "neighbors" (default): depth-1 BFS — chunks tied to the matched entity\'s direct neighbours. "ppr" (T1-4): Personalized PageRank, seeded from every matched entity — surfaces structurally-relevant nodes multiple hops away (HippoRAG 2). "paths" (T1-5): relational paths between entity pairs — best for "how do X and Y relate" questions; falls back to "neighbors" when only one entity matched.',
    },
    chatGraphRoutingPathModeNeighbors: { de: 'Nachbarn (Standard, depth-1 BFS)', en: 'Neighbors (default, depth-1 BFS)' },
    chatGraphRoutingPathModePPR: { de: 'Personalized PageRank (T1-4)', en: 'Personalized PageRank (T1-4)' },
    chatGraphRoutingPathModePaths: { de: 'Relationale Pfade (T1-5)', en: 'Relational paths (T1-5)' },
    chatGraphRoutingPPRDamping: { de: 'PPR: Damping (1 - Teleport)', en: 'PPR: damping (1 - teleport)' },
    chatGraphRoutingPPRDampingHelp: {
        de: 'Damping-Faktor des Personalized PageRank (Standard: 0.85; HippoRAG 2). Höher = längere Random Walks, mehr Multi-Hop-Struktur; niedriger = stärker um die Seed-Entities herum konzentriert. Bereich (0, 1).',
        en: 'Damping factor of Personalized PageRank (default: 0.85; HippoRAG 2). Higher = longer random walks, more multi-hop structure; lower = tighter concentration around the seed entities. Range (0, 1).',
    },
    chatGraphRoutingPPRMaxIter: { de: 'PPR: max. Iterationen', en: 'PPR: max iterations' },
    chatGraphRoutingPPRMaxIterHelp: {
        de: 'Hard-Cap auf PPR-Iterationen. Graphen konvergieren typischerweise nach 5-10 Iterationen in dichten Regionen, langsamer in spärlichen. Bereich [1, 100]; Default 20.',
        en: 'Hard cap on PPR iterations. Graphs typically converge in 5-10 iterations in dense regions, slower in sparse ones. Range [1, 100]; default 20.',
    },
    chatGraphRoutingPPRTopEntities: { de: 'PPR: Top-K-Entities für Chunk-Projektion', en: 'PPR: top-K entities for chunk projection' },
    chatGraphRoutingPPRTopEntitiesHelp: {
        de: 'Wie viele Entities mit höchstem PPR-Score (außer Seeds) für die Chunk-Sammlung berücksichtigt werden. Bereich [1, 50]; Default 10. Höher = breiter aber potenziell schwächeres Signal pro Chunk.',
        en: 'How many top-PPR-score entities (excluding seeds) feed the chunk-collection step. Range [1, 50]; default 10. Higher = broader pool but potentially weaker signal per chunk.',
    },
    chatGraphRoutingPathsMaxLen: { de: 'Pfade: max. Pfadlänge (Kanten)', en: 'Paths: max path length (edges)' },
    chatGraphRoutingPathsMaxLenHelp: {
        de: 'Hard-Cap auf die Pfadlänge im PathRAG-Enumerator. Multi-Hop-Reasoning profitiert selten von Pfaden länger als 3 Hops auf KG-skaligen Graphen, und der Pfadzähler wächst kombinatorisch. Bereich [1, 6]; Default 3.',
        en: 'Hard cap on the path length the PathRAG enumerator walks. Multi-hop reasoning rarely benefits past 3 hops on KG-scale graphs, and the path count grows combinatorially. Range [1, 6]; default 3.',
    },
    chatGraphRoutingPathsMaxPaths: { de: 'Pfade: max. Anzahl Pfade', en: 'Paths: max number of paths' },
    chatGraphRoutingPathsMaxPathsHelp: {
        de: 'Wie viele Pfade pro Entity-Paar zurückgegeben werden. Surfaced alternative Routen, ohne den Chunk-Pool zu überschwemmen. Bereich [1, 50]; Default 5.',
        en: 'Number of paths returned per entity pair. Surfaces alternative routes without swamping the chunk pool. Range [1, 50]; default 5.',
    },

    // ---------------------------------------------------------------
    // T2-4 Dynamic alpha hybrid search
    // ---------------------------------------------------------------
    hybridDynamicAlphaEnabled: { de: 'Dynamischer Alpha-Shift (rare→BM25, häufig→Reranker)', en: 'Dynamic alpha shift (rare→BM25, common→reranker)' },
    hybridDynamicAlphaEnabledHelp: {
        de: 'Verschiebt das effektive `rerank_blend_alpha` pro Anfrage auf Basis der BPE-Token-Seltenheit der Query. Anfragen mit seltenen Token (genannte Entities, Fehlercodes, technische Begriffe) senken α (mehr BM25-Gewicht); Anfragen mit häufigen Token (allgemein-konversationelle Phrasen) erhöhen α (mehr Reranker-Gewicht). Orthogonal zu den per-Route Alpha-Overrides — die werden zuerst aufgelöst, dann wendet diese Heuristik ihren Shift an. Standard: aus.',
        en: 'Shifts the effective `rerank_blend_alpha` per query based on BPE-token rarity in the query text. Queries with rare tokens (named entities, error codes, technical terms) lower α (more BM25 weight); queries with common tokens (general conversational phrasings) raise α (more reranker weight). Orthogonal to the per-route alpha overrides — those resolve first, then this heuristic applies its shift. Default: off.',
    },
    hybridDynamicAlphaSensitivity: { de: 'Dynamischer Alpha-Shift: Empfindlichkeit', en: 'Dynamic alpha shift: sensitivity' },
    hybridDynamicAlphaSensitivityHelp: {
        de: 'Maximale Größe des per-Query α-Shifts. Bei 0 ist die Heuristik effektiv aus (gibt baseAlpha unverändert zurück), auch wenn der Schalter oben an ist; bei 1 kann die seltenste Query α um bis zu (1 - neutral) ≈ 0.6 verschieben. Standard 0.3 hält Shifts im ±0.18-Band — groß genug, um zu wirken, klein genug, dass eine übersteuerte Query in einem sinnvollen α-Bereich bleibt. Bereich [0, 1].',
        en: 'Caps the magnitude of the per-query α shift. At 0 the heuristic is effectively off (returns baseAlpha unchanged) even with the flag on; at 1 the most-rare query can shift α by up to (1 - neutral) ≈ 0.6. Default 0.3 keeps shifts in the ±0.18 band — large enough to matter, small enough that an over-corrected query stays in a sensible α range. Range [0, 1].',
    },

    // ---------------------------------------------------------------
    // T2-2 RAPTOR Leiden clustering
    // ---------------------------------------------------------------
    raptorClusteringAlgorithm: { de: 'RAPTOR: Clustering-Algorithmus', en: 'RAPTOR: clustering algorithm' },
    raptorClusteringAlgorithmHelp: {
        de: 'Pro-Ebene Clustering-Methode im RAPTOR-Builder. "K-Means" (Default): fixierter k = ceil(N / branching_factor) mit Lloyd-Algorithmus, das v1-Verhalten. "Leiden" (T2-2): Modularitäts-basierte Community-Detection über einem k-NN-Cosinus-Ähnlichkeitsgraphen — Clusteranzahl ergibt sich aus der Graph-Topologie, nicht aus einer Vorgabe. Heterogene Dokumente liefern damit mehr, engere Cluster; homogene weniger und größere. branching_factor wird auf dem Leiden-Pfad ignoriert. Zitiertes Paper (Frontiers 2025): +20% QuALITY-Genauigkeit auf heterogenen Dokumenten.',
        en: 'Per-level clustering pass in the RAPTOR builder. "K-Means" (default): fixed k = ceil(N / branching_factor) Lloyd\'s algorithm — the v1 behaviour. "Leiden" (T2-2): modularity-based community detection over a k-NN cosine-similarity graph — cluster count is determined by graph topology, not pre-specified. Heterogeneous documents yield more, tighter clusters; homogeneous ones yield fewer, larger ones. branching_factor is ignored on the Leiden path. Cited Frontiers 2025 paper: +20 % QuALITY accuracy on heterogeneous documents.',
    },
    raptorClusteringAlgorithmKMeans: { de: 'K-Means (Standard, fixiertes k)', en: 'K-Means (default, fixed k)' },
    raptorClusteringAlgorithmLeiden: { de: 'Leiden (modularitäts-adaptiv)', en: 'Leiden (modularity-adaptive)' },
    raptorLeidenResolution: { de: 'RAPTOR: Leiden-Auflösung (γ)', en: 'RAPTOR: Leiden resolution (γ)' },
    raptorLeidenResolutionHelp: {
        de: 'γ für die Modularitätsformel im Leiden-Algorithmus. γ > 1 produziert mehr, kleinere Communities; γ < 1 produziert weniger, größere. Default 1.0 entspricht der klassischen Newman-Girvan-Modularität und dem Frontiers-2025-Setup. Nur wirksam, wenn der Clustering-Algorithmus auf "Leiden" gesetzt ist. Bereich (0, 10].',
        en: 'γ for the modularity formula in the Leiden algorithm. γ > 1 produces more, smaller communities; γ < 1 produces fewer, larger ones. Default 1.0 matches the classical Newman-Girvan modularity and the Frontiers 2025 setup. Only effective when the clustering algorithm is set to "Leiden". Range (0, 10].',
    },

    // ---------------------------------------------------------------
    // HyPE (Hypothetical Prompt Embeddings)
    // ---------------------------------------------------------------
    hyPEEnabled: { de: 'HyPE: hypothetische Fragen beim Ingest erzeugen', en: 'HyPE: generate hypothetical questions at ingest' },
    hyPEQuestionsPerChunk: { de: 'HyPE-Fragen pro Chunk', en: 'HyPE questions per chunk' },
    hyPEModel: { de: 'HyPE-Modell (Fast-Tier-Standard)', en: 'HyPE model (fast-tier default)' },
    hyPESearchEnabled: { de: 'HyPE: Frage-Embeddings bei der Suche nutzen', en: 'HyPE: use question embeddings at query time' },

    // ---------------------------------------------------------------
    // T2-3 ECoRAG evidentiality compression
    // ---------------------------------------------------------------
    agentSectionCompression: { de: 'Kontext-Kompression', en: 'Context compression' },
    chatContextCompressionEnabled: { de: 'Evidentialitäts-basierte Kompression (ECoRAG)', en: 'Evidentiality-based compression (ECoRAG)' },
    chatContextCompressionEnabledHelp: {
        de: 'Wenn aktiviert UND die Chunk-Anzahl nach Reranking das Minimum überschreitet: ein zusätzlicher Fast-Tier-LLM-Call bewertet jeden Chunk, ob er DIREKTE Belege zur Beantwortung der Frage liefert (im Unterschied zu reiner Themen-Relevanz, die der Reranker schon erfasst hat). Chunks unterhalb des Schwellwerts werden vor der Prompt-Assemblierung verworfen. Reduziert Distractor-Chunks, die richtige Antworten in langen Pools verwässern. Skipped im Long-Context-Modus (würde den breiten Pool wieder einengen). Kosten: ein Fast-Tier-LLM-Call pro Chat-Turn mit ausreichender Chunk-Anzahl. Standard: aus.',
        en: 'When on AND the post-rerank chunk count exceeds the minimum: one extra fast-tier LLM call scores every chunk on whether it provides DIRECT evidence for answering the query (distinct from topical relevance, which the reranker already captured). Chunks below the threshold drop out before prompt assembly. Reduces distractor chunks that dilute correct answers in long pools. Skipped in long-context mode (would re-narrow the wide pool). Cost: one fast-tier LLM call per chat turn with sufficient chunk count. Default: off.',
    },
    chatContextCompressionMinChunks: { de: 'Kompression: minimale Chunk-Anzahl', en: 'Compression: minimum chunk count' },
    chatContextCompressionMinChunksHelp: {
        de: 'Schwellwert für die Chunk-Anzahl, unterhalb dessen der Kompressor übersprungen wird — kleine Kandidatenpools haben selten verwerfbare Distractoren und sind den LLM-Call nicht wert. Bereich [1, 50]; Default 15.',
        en: 'Chunk-count threshold below which the compressor is skipped — small candidate pools rarely have drop-able distractors and aren\'t worth the LLM call. Range [1, 50]; default 15.',
    },
    chatContextCompressionThreshold: { de: 'Kompression: Evidentialitäts-Schwellwert', en: 'Compression: evidentiality threshold' },
    chatContextCompressionThresholdHelp: {
        de: 'Evidentialitäts-Score, unterhalb dessen ein Chunk verworfen wird. Bereich [0.0, 1.0]; Default 0.3. Niedriger = strenger (mehr Chunks behalten); höher = aggressivere Kompression (mehr verworfen). 0.3 wahrt schwache Belege, da die Score-Verteilung des LLM oft im Bereich 0.4-0.6 selbst für relevante Passagen liegt.',
        en: 'Evidentiality score below which a chunk is dropped. Range [0.0, 1.0]; default 0.3. Lower = stricter (more chunks kept); higher = aggressive compression (more dropped). 0.3 errs on "keep weak evidence" since the LLM\'s score distribution often clusters around 0.4-0.6 even for relevant passages.',
    },
    chatContextCompressionModel: { de: 'Kompression: Modell-Override', en: 'Compression: model override' },
    chatContextCompressionModelHelp: {
        de: 'LLM für den Evidentialitäts-Klassifikator. Leer = Fast-Tier-Resolver (per-task → model_tier_fast → Chat-Modell des Themas). Aufgabe ist Structured-Output (ein JSON-Objekt mit N Floats), kein Reasoning — ein kleines schnelles Modell reicht.',
        en: 'LLM used for the evidentiality classifier. Empty = fast-tier resolver (per-task → model_tier_fast → the topic’s chat model). The task is constrained output (one JSON object with N floats), not reasoning — a small fast model is sufficient.',
    },

    // ---------------------------------------------------------------
    // In-chat document comparison
    // ---------------------------------------------------------------
    agentSectionCompare: { de: 'Dokumentenvergleich (im Chat)', en: 'In-chat document comparison' },
    chatCompareEnabled: { de: 'Dokumentenvergleich aktivieren', en: 'Enable document comparison' },
    chatCompareEnabledHelp: {
        de: 'Master-Schalter. Wenn aktiviert, lässt sich ein Dokument über die API abschnittsweise gegen die Quellen des Themas vergleichen. Die Web-App bietet dafür keinen Einstieg. Standard: aus.',
        en: 'Master gate. When on, a document can be compared section by section against the topic’s sources through the API. The web app has no entry point for it. Default: off.',
    },
    chatCompareModel: { de: 'Vergleich: Modell-Override', en: 'Comparison: model override' },
    chatCompareModelHelp: {
        de: 'Optionaler Fast-Tier-Modell-Override für den Vergleich. Leer lassen, um model_tier_fast zu verwenden.',
        en: 'Optional fast-tier model override for the comparison. Leave blank to use model_tier_fast.',
    },
    chatCompareMaxSections: { de: 'Vergleich: max. Abschnitte', en: 'Comparison: max sections' },
    chatCompareMaxSectionsHelp: {
        de: 'Obergrenze für die Anzahl der aus dem angehängten Dokument verglichenen Abschnitte. Bereich [1, 500]; Default 60.',
        en: 'Upper bound on the number of sections compared from the attached document. Range [1, 500]; default 60.',
    },
    chatCompareConcurrency: { de: 'Vergleich: Parallelität', en: 'Comparison: concurrency' },
    chatCompareConcurrencyHelp: {
        de: 'Anzahl der parallel verarbeiteten Abschnitts-Vergleiche. Bereich [1, 32]; Default 6.',
        en: 'Number of section comparisons processed in parallel. Range [1, 32]; default 6.',
    },
    chatComparePeersPerSection: { de: 'Vergleich: Peers pro Abschnitt', en: 'Comparison: peers per section' },
    chatComparePeersPerSectionHelp: {
        de: 'Anzahl der pro Dokumentabschnitt abgerufenen Korpus-Gegenstücke (Peers). Bereich [1, 20]; Default 5.',
        en: 'Number of corpus counterparts (peers) retrieved per document section. Range [1, 20]; default 5.',
    },
    chatCompareAttachmentTtlHours: { de: 'Vergleich: Anhang-TTL (Stunden)', en: 'Comparison: attachment TTL (hours)' },
    chatCompareAttachmentTtlHoursHelp: {
        de: 'Lebensdauer hochgeladener Vergleichs-Anhänge in Stunden. Bereich [1, 720]; Default 24. Hinweis: wird beim Start angewendet — Neustart erforderlich, damit Änderungen wirken.',
        en: 'Lifetime of uploaded comparison attachments in hours. Range [1, 720]; default 24. Note: applied at startup — restart required for changes to take effect.',
    },
    chatCompareMaxFileBytes: { de: 'Vergleich: max. Dateigröße (Bytes)', en: 'Comparison: max file size (bytes)' },
    chatCompareMaxFileBytesHelp: {
        de: 'Upload-Größenbegrenzung für Vergleichs-Anhänge in Bytes. Bereich [1024, 104857600]; Default 10485760 (10 MB).',
        en: 'Upload size cap for comparison attachments, in bytes. Range [1024, 104857600]; default 10485760 (10 MB).',
    },

    // ---------------------------------------------------------------
    // Agent teams
    // ---------------------------------------------------------------
    agentSectionTeams: { de: 'Agenten-Teams', en: 'Agent teams' },
    agentsAllowPrivilegedTools: { de: 'Privilegierte Tools in Nutzer-Agenten erlauben', en: 'Allow privileged tools in user agents' },
    agentsAllowPrivilegedToolsHelp: {
        de: 'Erlaubt sql_query und web_search in nutzerdefinierten Agenten. Standard: aus.',
        en: 'Permits sql_query and web_search in user-created agents. Default: off.',
    },
    chatDriftEnabled: { de: 'DRIFT-Orchestrator', en: 'DRIFT orchestrator' },
    chatDriftEnabledHelp: {
        de: 'Iterative globale Synthese über KG-Community-Summaries. Benötigt kg_communities_enabled.',
        en: 'Iterative global synthesis over KG community summaries. Requires kg_communities_enabled.',
    },
    chatCommunitySearchEnabled: { de: 'Community-Suche', en: 'Community search' },
    chatCommunitySearchEnabledHelp: {
        de: 'Fügt KG-Community-Summaries dem Antwortpool für globale Synthesefragen hinzu.',
        en: 'Adds KG community summaries to the answer pool for global-synthesis questions.',
    },

    // ---------------------------------------------------------------
    // Date-aware chat
    // ---------------------------------------------------------------
    agentSectionDateAware: { de: 'Datumsbewusster Chat', en: 'Date-aware chat' },
    chatDateAwarenessEnabled: { de: 'Datumsbewusstsein aktivieren', en: 'Enable date awareness' },
    chatDateAwarenessEnabledHelp: {
        de: 'Kill-Switch. Wenn aktiviert, wird das aktuelle Datum (in der unten konfigurierten Zeitzone aufgelöst) in den Antwort-Prompt eingefügt, damit die Antwort-LLM relative Zeitangaben wie "heute" oder "seit letzter Woche" korrekt einordnen kann. Standard: an.',
        en: 'Kill switch. When on, the current date (resolved in the timezone configured below) is injected into the answer prompt so the answer LLM can correctly interpret relative time references like "today" or "since last week". Default: on.',
    },
    chatDateTimezone: { de: 'Zeitzone', en: 'Timezone' },
    chatDateTimezoneHelp: {
        de: 'IANA-Zeitzonenkennung, die zur Auflösung von "heute" für das Datumsbewusstsein verwendet wird. Default: Europe/Berlin.',
        en: 'IANA timezone identifier used to resolve "today" for date awareness. Default: Europe/Berlin.',
    },
    chatDateToolsEnabled: { de: 'Datums-Tool aktivieren ("Kürzlich hinzugefügt")', en: 'Enable date tool (recent documents)' },
    chatDateToolsEnabledHelp: {
        de: 'Aktiviert das MCP-Tool recent_documents, mit dem die Antwort-LLM gezielt nach kürzlich hinzugefügten Dokumenten fragen kann (z. B. "was wurde heute hinzugefügt"). Zeitfenster basieren auf dem Ingest-Datum der Quelle, nicht auf ihrem Inhaltsdatum. Erfordert zusätzlich, dass Antwort-Tools (chat_answer_tools_enabled) aktiviert sind. Standard: aus.',
        en: 'Enables the recent_documents MCP tool, letting the answer LLM specifically ask for recently added documents (e.g. "what was added today"). Windows are based on a source\'s ingest date, not its content date. Also requires answer-time tools (chat_answer_tools_enabled) to be enabled. Default: off.',
    },
    chatDateToolsMaxResults: { de: 'Datums-Tool: max. Ergebnisse', en: 'Date tool: max results' },
    chatDateToolsMaxResultsHelp: {
        de: 'Obergrenze für die Anzahl der vom recent_documents-Tool zurückgegebenen Dokumente. Bereich [1, 500]; Default 50.',
        en: 'Upper bound on the number of documents returned by the recent_documents tool. Range [1, 500]; default 50.',
    },
    chatRecencyListingEnabled: { de: 'Neuheits-Listing aktivieren ("Was ist neu?")', en: 'Enable recency listing ("What\'s new?")' },
    chatRecencyListingEnabledHelp: {
        de: 'Kill-Switch. Fragen wie "Welche neuen Meldungen gibt es?" werden deterministisch beantwortet: Die Suche wird auf kürzlich hinzugefügte Dokumente eingegrenzt und die vollständige Quellenliste des Zeitfensters wird der Antwort-LLM mitgegeben — semantische Suche allein liefert für solche Fragen nur eine zufällige Teilmenge. Standard: an.',
        en: 'Kill switch. Questions like "Which new advisories are there?" are answered deterministically: retrieval is scoped to recently added documents and the complete source listing for the window is provided to the answer LLM — semantic search alone returns an arbitrary subset for such questions. Default: on.',
    },
    chatRecencyListingNameMatchEnabled: { de: 'Neuheits-Listing: Namens-Kennzeichnung berücksichtigen', en: 'Recency listing: match name labels' },
    chatRecencyListingNameMatchEnabledHelp: {
        de: 'Manche Korpora kennzeichnen neue Einträge im Dateinamen (z.B. CERT-Advisories mit "NEU" vs. "UPDATE"). Wenn aktiviert und die Frage "neu" erwähnt, werden auch so gekennzeichnete Dokumente außerhalb des Zeitfensters in Liste und Suche einbezogen. Standard: an.',
        en: 'Some corpora label new items in the file name (e.g. CERT advisories with "NEU" vs. "UPDATE"). When on and the question mentions "new", documents labeled this way outside the time window are also included in the listing and retrieval. Default: on.',
    },
    chatRecencyListingWindowDays: { de: 'Neuheits-Listing: Zeitfenster (Tage)', en: 'Recency listing: window (days)' },
    chatRecencyListingWindowDaysHelp: {
        de: 'Zeitfenster, auf das sich "neu" bezieht, wenn die Frage keines nennt ("in den letzten 5 Tagen" überschreibt diesen Wert). Bereich [1, 365]; Default 7.',
        en: 'Window that "new" resolves to when the question names none (an explicit "in the last 5 days" overrides this value). Range [1, 365]; default 7.',
    },
    chatRecencyListingMaxResults: { de: 'Neuheits-Listing: max. Einträge', en: 'Recency listing: max entries' },
    chatRecencyListingMaxResultsHelp: {
        de: 'Obergrenze für die eingefügte Quellenliste. Wird sie erreicht, weist die Antwort darauf hin, dass die Liste unvollständig ist. Bereich [1, 500]; Default 50.',
        en: 'Upper bound on the injected source listing. When hit, the answer discloses that the list is incomplete. Range [1, 500]; default 50.',
    },

    // ---------------------------------------------------------------
    // Night sync window
    // ---------------------------------------------------------------
    agentSectionSyncWindow: { de: 'Nächtliches Synchronisationsfenster', en: 'Night sync window' },
    syncWindowStartHour: { de: 'Fensterbeginn (Stunde)', en: 'Window start (hour)' },
    syncWindowEndHour: { de: 'Fensterende (Stunde)', en: 'Window end (hour)' },
    syncWindowTimezone: { de: 'Zeitzone', en: 'Timezone' },
    syncWindowHelp: {
        de: 'Automatische Synchronisationen (RSS, Confluence, Git) laufen ausschließlich in diesem Fenster und werden gleichmäßig darüber verteilt. Änderungen wirken innerhalb von 5 Minuten, verschieben aber nur noch nicht eingeplante Läufe.',
        en: 'Automatic syncs (RSS, Confluence, git) run only inside this window and are spread across it. Changes take effect within 5 minutes but only move runs that are not yet scheduled.',
    },

    // ---------------------------------------------------------------
    // T2-1 Long-context (System 2) routing
    // ---------------------------------------------------------------
    chatLongcontextEnabled: { de: 'Long-Context-Routing (System 2)', en: 'Long-context routing (System 2)' },
    chatLongcontextEnabledHelp: {
        de: 'Wenn aktiviert UND eine complex_reasoning-Frage als globale Synthesefrage klassifiziert wird ("Fasse alle Befunde zusammen", "Überblick über alle Dokumente", "Welche Widersprüche gibt es"): die Suche wird auf einen erheblich breiteren Chunk-Pool (LongContextTopK ≈ 200 Chunks) umgeleitet, MMR / Score-Drop / Parent-Child-Swap werden übersprungen, und der Chat-Pipeline-Token-Budget springt auf das Long-Context-Budget unten. ACHTUNG: kann die per-Turn-LLM-Kosten um ~30× erhöhen wenn das Gate feuert. Vor breiter Aktivierung die Feuer-Rate via `rag_longcontext_route_total{outcome="fired"}` beobachten. Klassifikator ist eine Schlüsselwort-Heuristik (DE+EN); LLM-basierte Klassifikation ist ein Follow-up. Standard: aus.',
        en: 'When on AND a complex_reasoning query is classified as global-synthesis ("summarise all findings", "overview of every document", "contradictions in these sources"): search routes to a much wider chunk pool (LongContextTopK ≈ 200 chunks), MMR / score-drop / parent-child swap are skipped, and the chat-pipeline token budget jumps to the long-context budget below. CAUTION: can raise per-turn LLM cost ~30× when the gate fires. Watch the firing rate via `rag_longcontext_route_total{outcome="fired"}` before enabling broadly. Classifier is a keyword heuristic (EN+DE); LLM-based classification is a follow-up. Default: off.',
    },
    chatLongcontextMaxTokens: { de: 'Long-Context: Token-Budget', en: 'Long-context: token budget' },
    chatLongcontextMaxTokensHelp: {
        de: 'Token-Budget-Obergrenze, die die Chat-Schicht auf den Long-Context-Chunk-Pool vor der Prompt-Assemblierung anwendet. Bereich [10.000, 500.000]; Default 100.000. 100k erlaubt ~200 Chunks à ~500 Token aber bleibt deutlich unter den meisten Produktionsmodell-Kontextfenstern (1M auf neueren Gemini/Claude-Tieren, 200k auf Sonnet).',
        en: 'Token-budget ceiling the chat layer applies to the long-context chunk pool before prompt assembly. Range [10,000, 500,000]; default 100,000. 100 k accommodates ~200 chunks at ~500 tokens each but stays well under most production model context windows (1 M on the latest Gemini/Claude tiers, 200 k on Sonnet).',
    },
    chatLongcontextMode: { de: 'Long-Context: Verarbeitung', en: 'Long-context: consumer' },
    chatLongcontextModeFlat: { de: 'flat — kompletter Chunk-Pool roh an das Antwortmodell', en: 'flat — whole chunk pool raw to the answer model' },
    chatLongcontextModeMapReduce: { de: 'map_reduce — erst Befunde je Chunk-Gruppe extrahieren', en: 'map_reduce — extract findings per chunk group first' },
    chatLongcontextModeHelp: {
        de: 'Wie der breite Chunk-Pool (bis ~200 Chunks) zur Antwort wird. flat = bisheriges Verhalten: der komplette, aufs Token-Budget gekürzte Pool geht roh an das Antwortmodell. map_reduce = pro Chunk-Gruppe zuerst ein günstiger Fast-Tier-Aufruf, der je Quelle eine Aussage plus wörtliches Zitat extrahiert; das Antwortmodell sieht dann nur diese Befunde und die Quellenüberschriften, nicht die Rohtexte. Vorteil: deutlich kürzerer Antwort-Prompt und weniger Positionsbias über 200 Chunks. Kosten: ein zusätzlicher Fast-Tier-Aufruf je Gruppe. Achtung: eine Quelle, zu der kein Befund extrahiert wurde, kann in der Antwort nicht mehr zitiert werden. Scheitert eine Gruppe, gehen deren Rohtexte (erste 600 Zeichen je Chunk) als Ersatz-Befunde in den Prompt — Belege gehen nie still verloren. Wirkt nur, wenn Long-Context aktiv ist. Standard: map_reduce (seit Wave 5; gemessen: 34 von 36 entscheidbaren Richtervergleichen, Abdeckung +5,0 Prozentpunkte, Laufzeit 1,28x). Ein nicht erkannter Wert fällt auf flat zurück.',
        en: 'How the wide chunk pool (up to ~200 chunks) becomes an answer. flat = today\'s behaviour: the whole token-budgeted pool goes to the answer model raw. map_reduce = one cheap fast-tier call per chunk group first, extracting one claim plus a verbatim quote per source; the answer model then sees only those findings and the source headers, not the raw bodies. Upside: a much shorter answer prompt and less position bias across 200 chunks. Cost: one extra fast-tier call per group. Caveat: a source no finding surfaced can no longer be cited in the answer. If a group fails, its raw text (first 600 characters per chunk) enters the prompt as fallback findings — evidence is never silently dropped. Only has an effect when long-context is on. Default: map_reduce (since Wave 5; measured: 34 of 36 decisive judge pairs, coverage +5.0 pp, 1.28x wall time). An unrecognised value falls back to flat.',
    },
    chatLongcontextMapGroupSize: { de: 'Long-Context: Chunks je Gruppe', en: 'Long-context: chunks per group' },
    chatLongcontextMapGroupSizeHelp: {
        de: 'Wie viele Chunks ein Extraktionsaufruf im map_reduce-Modus sieht. Bereich [2, 32]; Default 8. Kleinere Gruppen bedeuten mehr Aufrufe, aber weniger Positionsbias innerhalb eines Aufrufs; größere Gruppen sind billiger, erzeugen aber wieder genau die Verdrängung, gegen die die Map-Stufe existiert. Nur im Modus map_reduce wirksam.',
        en: 'How many chunks one extraction call sees in map_reduce mode. Range [2, 32]; default 8. Smaller groups mean more calls but less within-call position bias; larger groups are cheaper but re-create exactly the crowding the map stage exists to avoid. Only effective in map_reduce mode.',
    },
    chatLongcontextMapConcurrency: { de: 'Long-Context: parallele Extraktionen', en: 'Long-context: map concurrency' },
    chatLongcontextMapConcurrencyHelp: {
        de: 'Obergrenze gleichzeitiger Extraktionsaufrufe der Map-Stufe pro Chat-Turn. Bereich [1, 32]; Default 6. Dies ist eine Grenze pro Turn — die deploymentweite Obergrenze ist AI_MAX_CONCURRENT_REQUESTS. Nur im Modus map_reduce wirksam.',
        en: 'Upper bound on simultaneous map-stage extraction calls per chat turn. Range [1, 32]; default 6. This is a per-turn cap — the deployment-wide ceiling is AI_MAX_CONCURRENT_REQUESTS. Only effective in map_reduce mode.',
    },

    prompt: { de: 'Prompt', en: 'Prompt' },
    start: { de: 'Starten', en: 'Start' },

    // Usage-policy acceptance (AI-use notice, PolicyAcceptanceDialog)
    policyNoticeTitle: { de: 'Hinweis zur Nutzung von KI', en: 'Notice on the use of AI' },
    policyNoticeAiSystem: {
        de: 'Du arbeitest hier mit einem KI-System. Antworten, Zusammenfassungen und andere Ausgaben erzeugt ein Sprachmodell, nicht ein Mensch.',
        en: 'You are working with an AI system here. Answers, summaries and other output are generated by a language model, not by a person.',
    },
    policyNoticeCheckOutput: {
        de: 'KI-Ausgaben können ungenau, unvollständig oder diskriminierend sein und Quellen falsch wiedergeben. Prüfe jede Ausgabe kritisch, bevor du sie weiterverwendest.',
        en: 'AI output can be inaccurate, incomplete or discriminatory and can misquote its sources. Check every output critically before you use it.',
    },
    policyNoticeResponsibility: {
        de: 'Das KI-System darf nicht für private Zwecke eingesetzt werden. Du bist für deine Eingaben, hochgeladene Inhalte und die Weiterverwendung des KI-Outputs verantwortlich. Deine Rechte und Pflichten sind in den {terms} und der {privacy} beschrieben.',
        en: 'The AI system must not be used for private purposes. You are responsible for what you enter and upload and for how you reuse the AI output. Your rights and obligations are described in the {terms} and the {privacy}.',
    },
    policyNoticeConfirm: {
        de: 'Ich habe den Hinweis gelesen und akzeptiere die Nutzungsbedingungen.',
        en: 'I have read this notice and accept the terms of use.',
    },
    policyNoticeAccept: { de: 'Akzeptieren', en: 'Accept' },
    opensInNewTab: { de: 'öffnet in neuem Tab', en: 'opens in a new tab' },
    policyNoticeUpdated: {
        de: 'Der Hinweis wurde gerade aktualisiert. Bitte lies ihn noch einmal.',
        en: 'The notice was just updated. Please read it again.',
    },
    policyNoticeLoadFailedTitle: { de: 'Hinweis konnte nicht geladen werden', en: 'The notice could not be loaded' },
    policyNoticeLoadFailedText: {
        de: 'Wir konnten nicht prüfen, ob du den Hinweis zur Nutzung von KI schon akzeptiert hast. Die App ist erst danach nutzbar. Bitte versuche es erneut.',
        en: 'We could not check whether you have already accepted the notice on the use of AI. The app can only be used after that. Please try again.',
    },
    policyNoticeRetry: { de: 'Erneut versuchen', en: 'Try again' },
    policyAcceptanceSection: { de: 'Hinweis zur KI-Nutzung', en: 'AI-use notice' },
    policyAcceptanceVersion: { de: 'Version des Hinweises', en: 'Notice version' },
    policyAcceptanceVersionHelp: {
        de: 'Alle Nutzenden müssen den Hinweis zur KI-Nutzung einmal je Version akzeptieren, bevor sie die App verwenden. Eine neue Version (z. B. das „Stand"-Datum der Nutzungsbedingungen) fragt alle erneut. Leer = kein Hinweis. Buchstaben, Ziffern, „.", „_" und „-", höchstens 64 Zeichen. Gilt nur für die Web-App, nicht für API-Schlüssel.',
        en: 'Every user has to accept the AI-use notice once per version before using the app. A new version (e.g. the terms\' "as of" date) asks everyone again. Empty = no notice. Letters, digits, ".", "_" and "-", at most 64 characters. Applies to the web app only, not to API keys.',
    },

    // Assistant settings: Startseite + Verhalten (translations.assistant.ts)
    ...assistantTranslations,

    // Agent step timeline above an answer (translations.agentSteps.ts)
    ...agentStepsTranslations,

    // Topic settings workflow view (translations.workflow.ts)
    ...workflowTranslations,
    ...filesTranslations,
    // Admin console strings that were hardcoded in the components (translations.admin.ts)
    ...adminTranslations,
    // Translation extension: page, glossaries, invite link, admin section (translations.translator.ts)
    ...translatorTranslations,

    // Local accounts: admin users panel, local-login switch, /setup-password, own password (translations.localAccounts.ts)
    ...localAccountsTranslations,

    // In-app notifications: bell, page, preferences, copy (translations.notifications.ts)
    ...notificationsTranslations,
};
