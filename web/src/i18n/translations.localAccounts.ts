/**
 * Local accounts (username + password, managed in the app): the admin users
 * panel's create/edit/link/disable screens, the local-login switch in the
 * login-providers panel, the public page `/setup-password` and changing your
 * own password in the profile settings. Spread into `translations`;
 * placeholders in braces are replaced at the call site.
 */
export const localAccountsTranslations = {
    // Admin users panel
    luAddUser: { de: 'Konto anlegen', en: 'Add account' },
    luCreateTitle: { de: 'Neues lokales Konto', en: 'New local account' },
    luCreateIntro: {
        de: 'Das Konto meldet sich mit Benutzername und Passwort an. Das Passwort legt die Person selbst fest, über einen Einrichtungslink, den du nach dem Anlegen erhältst.',
        en: 'The account signs in with username and password. The person sets the password themselves, through a setup link you get once the account is created.',
    },
    luCreate: { de: 'Konto anlegen', en: 'Create account' },
    luEditTitle: { de: 'Konto bearbeiten', en: 'Edit account' },
    luUsernameHelp: {
        de: '3–50 Zeichen aus Buchstaben, Ziffern und . _ @ -, beginnend mit einem Buchstaben oder einer Ziffer.',
        en: '3–50 characters from letters, digits and . _ @ -, starting with a letter or digit.',
    },
    luUsernameRenameHelp: {
        de: 'Ein neuer Benutzername meldet das Konto überall ab.',
        en: 'A new username signs the account out everywhere.',
    },
    luUsernameSelfHelp: {
        de: 'Den eigenen Benutzernamen ändert ein anderer Superadmin: Eine Umbenennung meldet das Konto überall ab.',
        en: 'Another superadmin changes your own username: a rename signs the account out everywhere.',
    },
    luUsernameRequired: { de: 'Bitte einen Benutzernamen eingeben.', en: 'Please enter a username.' },
    luSetupLink: { de: 'Einrichtungslink', en: 'Setup link' },
    luResetLink: { de: 'Link zum Zurücksetzen', en: 'Reset link' },
    luIssueSetupLink: { de: 'Neuen Einrichtungslink erstellen', en: 'Create new setup link' },
    luIssueResetLink: { de: 'Passwort zurücksetzen', en: 'Reset password' },
    luConfirmIssueLink: {
        de: 'Für {username} gibt es schon einen offenen Link. Ein neuer Link macht ihn ungültig.',
        en: 'There is already an open link for {username}. A new link makes it invalid.',
    },
    luConfirmIssueReset: {
        de: 'Einen Link zum Zurücksetzen für {username} erstellen? Das bisherige Passwort gilt weiter, bis die Person mit dem Link ein neues festlegt.',
        en: 'Create a reset link for {username}? The current password stays valid until the person sets a new one with the link.',
    },
    luCreateLink: { de: 'Link erstellen', en: 'Create link' },
    luLinkTitle: { de: '{purpose} für {username}', en: '{purpose} for {username}' },
    pwSystemAccountNotice: {
        de: 'Ein Systemkonto: Das Passwort verwaltet die Installation, deshalb lässt es sich hier nicht ändern.',
        en: 'A system account: the installation manages its password, so it cannot be changed here.',
    },
    luSystemAccount: { de: 'Systemkonto', en: 'System account' },
    luSystemAccountNotice: {
        de: 'Ein Systemkonto verwaltet die Installation: Sie setzt Passwort und Rolle. Links, Deaktivieren, Rollenwechsel und Löschen sind deshalb gesperrt.',
        en: 'The installation manages a system account: it sets the password and role. Links, disabling, role changes and deleting are therefore blocked.',
    },
    luSystemAccountEditable: { de: 'Name und E-Mail kannst du ändern.', en: 'You can change the name and e-mail.' },
    luLinkPendingTitle: { de: 'Link für {username} wird erstellt', en: 'Creating a link for {username}' },
    luLinkOnce: {
        de: 'Kopiere den Link jetzt und gib ihn an die Person weiter. Er wird nur dieses eine Mal angezeigt, gilt bis {date} und lässt sich einmal verwenden.',
        en: 'Copy the link now and pass it on to the person. It is shown only this once, is valid until {date} and works once.',
    },
    luLinkField: { de: 'Link', en: 'Link' },
    luCopyLink: { de: 'Link kopieren', en: 'Copy link' },
    luLinkCopied: { de: 'Link kopiert', en: 'Link copied' },
    luSendInvite: { de: 'Einladung per E-Mail senden', en: 'Send invitation by e-mail' },
    luSendInviteHelp: {
        de: 'Der Einrichtungslink geht an die E-Mail-Adresse. Kopieren kannst du ihn trotzdem.',
        en: 'The setup link goes to the e-mail address. You can still copy it.',
    },
    luMailLink: { de: 'Per E-Mail senden', en: 'Send by e-mail' },
    luMailSending: { de: 'Wird gesendet …', en: 'Sending…' },
    luMailSent: { de: 'Link an {email} gesendet.', en: 'Link sent to {email}.' },
    luMailFailed: {
        de: '{reason} Der Link gilt trotzdem: Kopiere ihn und gib ihn selbst weiter.',
        en: '{reason} The link still works: copy it and pass it on yourself.',
    },
    luEmailChangeSpendsLink: {
        de: 'Eine neue Adresse macht den offenen Link ungültig.',
        en: 'A new address makes the open link invalid.',
    },
    luMailUnknown: {
        de: 'Der Server hat nicht geantwortet. Ob die E-Mail angekommen ist, ist unklar. Der Link gilt weiter: Kopiere ihn bei Bedarf und gib ihn selbst weiter.',
        en: 'The server did not answer. It is unclear whether the e-mail arrived. The link still works: copy it and pass it on yourself if needed.',
    },
    luCreatedLinkLater: {
        de: 'Den Einrichtungslink für {username} erstellst du über das Aktionsmenü des Kontos.',
        en: 'Create the setup link for {username} from the account\'s action menu.',
    },
    luMailError: { de: 'Die E-Mail konnte nicht gesendet werden.', en: 'The e-mail could not be sent.' },
    luDisable: { de: 'Deaktivieren', en: 'Disable' },
    luEnable: { de: 'Aktivieren', en: 'Enable' },
    luConfirmDisable: {
        de: '{username} deaktivieren? Das Konto wird sofort überall abgemeldet, kann sich nicht mehr anmelden, und seine API-Schlüssel funktionieren nicht mehr. Seine Daten bleiben erhalten; du kannst es jederzeit wieder aktivieren.',
        en: 'Disable {username}? The account is signed out everywhere at once, can no longer sign in, and its API keys stop working. Its data stays; you can enable it again at any time.',
    },
    luConfirmDisableTitle: { de: 'Konto deaktivieren', en: 'Disable account' },
    luStatus: { de: 'Status', en: 'Status' },
    luStatusActive: { de: 'Aktiv', en: 'Active' },
    luStatusDisabled: { de: 'Deaktiviert', en: 'Disabled' },
    luStatusPending: { de: 'Einrichtung offen', en: 'Setup pending' },
    luLoginMethod: { de: 'Anmeldung', en: 'Sign-in' },
    luLoginMethodLocal: { de: 'Lokal (Benutzername und Passwort)', en: 'Local (username and password)' },
    luLoginMethodLdap: { de: 'LDAP (Verzeichnis)', en: 'LDAP (directory)' },
    luLoginMethodOidc: { de: 'Single Sign-on (OIDC)', en: 'Single sign-on (OIDC)' },
    luOpenLink: { de: 'Offener Link', en: 'Open link' },
    luOpenLinkValue: { de: '{purpose}, gültig bis {date}', en: '{purpose}, valid until {date}' },
    luDisabledSince: { de: 'Deaktiviert seit {date}', en: 'Disabled since {date}' },
    luCreated: { de: 'Konto {username} angelegt', en: 'Account {username} created' },
    luSaved: { de: 'Konto gespeichert', en: 'Account saved' },
    luDisabledToast: { de: '{username} ist deaktiviert', en: '{username} is disabled' },
    luEnabledToast: { de: '{username} ist wieder aktiv', en: '{username} is active again' },
    luCreateError: { de: 'Das Konto konnte nicht angelegt werden.', en: 'The account could not be created.' },
    luSaveError: { de: 'Das Konto konnte nicht gespeichert werden.', en: 'The account could not be saved.' },
    luLinkError: { de: 'Der Link konnte nicht erstellt werden.', en: 'The link could not be created.' },
    luDisableError: { de: 'Das Konto konnte nicht deaktiviert werden.', en: 'The account could not be disabled.' },
    luEnableError: { de: 'Das Konto konnte nicht aktiviert werden.', en: 'The account could not be enabled.' },
    luLocalOffNotice: {
        de: 'Die lokale Anmeldung ist ausgeschaltet. Neue lokale Konten und Links gibt es erst wieder, wenn eine Superadministration sie unter „Authentifizierung" einschaltet. Nur Superadmin-Konten bekommen weiter Links.',
        en: 'Local sign-in is switched off. New local accounts and links are available again once a superadmin switches it on under "Authentication". Only superadmin accounts still get links.',
    },

    // Login providers panel: the local-login switch
    luLocalLogin: { de: 'Lokale Anmeldung', en: 'Local sign-in' },
    luLocalLoginHelp: {
        de: 'Anmeldung mit Benutzername und Passwort für lokale Konten. Ausgeschaltet melden sich nur Superadmins lokal an (Notzugang über /admin).',
        en: 'Sign-in with username and password for local accounts. Switched off, only superadmins sign in locally (emergency access via /admin).',
    },
    luLocalLoginEnvOverride: {
        de: 'Die Umgebungsvariable DISABLE_LOCAL_AUTH hält die lokale Anmeldung ausgeschaltet. Entferne sie, damit diese Einstellung greift.',
        en: 'The environment variable DISABLE_LOCAL_AUTH keeps local sign-in switched off. Remove it for this setting to apply.',
    },
    luConfirmLocalOff: {
        de: 'Lokale Anmeldung ausschalten? Lokale Konten außer Superadmins können sich dann nicht mehr anmelden, und offene Einrichtungslinks funktionieren nicht mehr.',
        en: 'Switch local sign-in off? Local accounts other than superadmins can no longer sign in, and open setup links stop working.',
    },
    luConfirmLocalOffTitle: { de: 'Lokale Anmeldung ausschalten', en: 'Switch off local sign-in' },
    luSwitchOff: { de: 'Ausschalten', en: 'Switch off' },
    luLocalLoginLoadError: { de: 'Die Einstellung zur lokalen Anmeldung konnte nicht geladen werden.', en: 'The local sign-in setting could not be loaded.' },

    // Public page /setup-password
    spTitleSetup: { de: 'Passwort festlegen', en: 'Set your password' },
    spTitleReset: { de: 'Neues Passwort festlegen', en: 'Set a new password' },
    spBadgeNew: { de: 'Neues Konto', en: 'New account' },
    spBadgeReset: { de: 'Konto aktualisieren', en: 'Update account' },
    spExpires: { de: 'Einmal nutzbar bis {date}', en: 'Single use, valid until {date}' },
    spChecking: { de: 'Link wird geprüft …', en: 'Checking the link…' },
    spNewPassword: { de: 'Neues Passwort', en: 'New password' },
    spRepeatPassword: { de: 'Passwort wiederholen', en: 'Repeat password' },
    spPasswordHelp: { de: 'Mindestens 8 Zeichen.', en: 'At least 8 characters.' },
    spTooShort: { de: 'Das Passwort braucht mindestens 8 Zeichen.', en: 'The password needs at least 8 characters.' },
    spMismatch: { de: 'Die Passwörter stimmen nicht überein.', en: 'The passwords do not match.' },
    spSubmit: { de: 'Passwort speichern', en: 'Save password' },
    spDoneTitle: { de: 'Passwort gespeichert', en: 'Password saved' },
    spDoneText: {
        de: 'Du kannst dich jetzt als {username} mit deinem neuen Passwort anmelden.',
        en: 'You can now sign in as {username} with your new password.',
    },
    spToLogin: { de: 'Zur Anmeldung', en: 'Go to sign-in' },
    spLinkProblemTitle: { de: 'Link nicht verwendbar', en: 'Link cannot be used' },
    spCheckFailedTitle: { de: 'Link konnte nicht geprüft werden', en: 'The link could not be checked' },
    spRetry: { de: 'Erneut versuchen', en: 'Try again' },
    spBackToApp: { de: 'Zurück zur App', en: 'Back to the app' },

    // Error codes (utils/userErrors.ts)
    errorAccountDisabled: {
        de: 'Dieses Konto ist deaktiviert. Wende dich an die Administration.',
        en: 'This account is disabled. Please contact the administrators.',
    },
    errorLocalAuthDisabled: {
        de: 'Die lokale Anmeldung ist ausgeschaltet.',
        en: 'Local sign-in is switched off.',
    },
    errorSetupLinkInvalid: {
        de: 'Dieser Link ist ungültig. Bitte die Administration um einen neuen.',
        en: 'This link is invalid. Please ask the administrators for a new one.',
    },
    errorSetupLinkUsed: {
        de: 'Dieser Link wurde schon verwendet. Melde dich an, oder bitte die Administration um einen neuen.',
        en: 'This link has already been used. Sign in, or ask the administrators for a new one.',
    },
    errorSetupLinkExpired: {
        de: 'Dieser Link ist abgelaufen (Links gelten 72 Stunden). Bitte die Administration um einen neuen.',
        en: 'This link has expired (links are valid for 72 hours). Please ask the administrators for a new one.',
    },
    errorPasswordInvalid: {
        de: 'Das Passwort braucht mindestens 8 Zeichen und darf höchstens 72 Bytes lang sein.',
        en: 'The password needs at least 8 characters and may be at most 72 bytes long.',
    },
    errorUsernameInvalid: {
        de: 'Benutzernamen haben 3–50 Zeichen aus Buchstaben, Ziffern und . _ @ - und beginnen mit einem Buchstaben oder einer Ziffer.',
        en: 'Usernames have 3–50 characters from letters, digits and . _ @ - and start with a letter or digit.',
    },
    errorUsernameTaken: { de: 'Diesen Benutzernamen gibt es schon.', en: 'This username already exists.' },
    errorUsernameReserved: {
        de: 'Dieser Benutzername ist reserviert: Er gehört einem Systemkonto oder wartet auf eine Einladung in ein Thema.',
        en: 'This username is reserved: it belongs to a system account or is waiting for a topic invitation.',
    },
    errorSystemAccount: {
        de: 'Das ist ein Systemkonto. Die Installation verwaltet es; diese Änderung ist gesperrt.',
        en: 'This is a system account. The installation manages it; this change is blocked.',
    },
    errorNotLocalAccount: { de: 'Das geht nur bei lokalen Konten.', en: 'This only works for local accounts.' },
    errorAccountNoEmail: {
        de: 'Das Konto hat keine E-Mail-Adresse. Trage eine ein oder gib den Link selbst weiter.',
        en: 'The account has no e-mail address. Add one or pass the link on yourself.',
    },
    errorPasswordLinkStale: {
        de: 'Dieser Link gilt nicht mehr: Er wurde verwendet oder ersetzt, oder er ist abgelaufen. Erstelle einen neuen.',
        en: 'This link no longer works: it was used or replaced, or it expired. Create a new one.',
    },

    // Profile settings: own password
    pwRowLabel: { de: 'Passwort', en: 'Password' },
    pwChange: { de: 'Passwort ändern', en: 'Change password' },
    pwCurrent: { de: 'Aktuelles Passwort', en: 'Current password' },
    pwWrongCurrent: { de: 'Das aktuelle Passwort stimmt nicht.', en: 'The current password is wrong.' },
    pwChanged: {
        de: 'Passwort geändert. Melde dich mit dem neuen Passwort wieder an.',
        en: 'Password changed. Sign in again with the new password.',
    },
    pwChangeError: { de: 'Das Passwort konnte nicht geändert werden.', en: 'The password could not be changed.' },
    pwSignOutNotice: {
        de: 'Danach wirst du überall abgemeldet, auch hier.',
        en: 'Afterwards you are signed out everywhere, here too.',
    },
    profileLocalNotice: {
        de: 'Name und Rolle ändert die Administration.',
        en: 'Name and role are changed by the administrators.',
    },
};
