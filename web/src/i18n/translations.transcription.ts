/**
 * Strings of the transcription view (components/transcription, pages/TranscriptionView). Spread
 * into `translations`; placeholders in braces are replaced at the call site.
 */
export const transcriptionTranslations = {
    // Navigation and page
    transcriptionNav: { de: 'Transkription', en: 'Transcription' },
    transcriptionTitle: { de: 'Transkription', en: 'Transcription' },
    transcriptionDescription: {
        de: 'Audiodateien in Text umwandeln.',
        en: 'Turn audio files into text.',
    },
    transcriptionUnavailable: {
        de: 'Die Transkription ist gerade nicht erreichbar.',
        en: 'Transcription is not available right now.',
    },
    transcriptionDisabled: {
        de: 'Die Transkription ist für dich nicht freigeschaltet.',
        en: 'Transcription is not switched on for you.',
    },

    // Choosing files
    transcriptionDropTitle: {
        de: 'Audiodateien hierher ziehen oder auswählen',
        en: 'Drop audio files here or choose them',
    },
    transcriptionDropHint: {
        de: 'MP3, WAV, M4A, MP4, OGG oder WebM, bis zu {size} MB pro Datei',
        en: 'MP3, WAV, M4A, MP4, OGG or WebM, up to {size} MB per file',
    },
    transcriptionRefusedTitle: {
        de: 'Einige Dateien wurden nicht hinzugefügt',
        en: 'Some files were not added',
    },
    transcriptionRefusedUnsupported: {
        de: '{name}: Dateityp wird nicht unterstützt',
        en: '{name}: file type is not supported',
    },
    transcriptionRefusedTooLarge: {
        de: '{name}: Datei ist größer als {size} MB',
        en: '{name}: file is larger than {size} MB',
    },
    transcriptionRefusedDuplicate: {
        de: '{name}: ist schon in der Liste',
        en: '{name}: is already in the list',
    },
    transcriptionRefusedDismiss: { de: 'Hinweis schließen', en: 'Dismiss' },

    // Settings of the next start
    transcriptionSettingsTitle: { de: 'Einstellungen', en: 'Settings' },
    transcriptionLanguage: { de: 'Sprache der Aufnahme', en: 'Language of the recording' },
    transcriptionLanguageAuto: { de: 'Automatisch erkennen', en: 'Detect automatically' },
    transcriptionLanguageDe: { de: 'Deutsch', en: 'German' },
    transcriptionLanguageEn: { de: 'Englisch', en: 'English' },
    transcriptionSpeakers: { de: 'Sprecher', en: 'Speakers' },
    transcriptionSpeakersAuto: { de: 'Automatisch', en: 'Automatic' },
    transcriptionSpeakersSingle: { de: 'Ein Sprecher', en: 'One speaker' },
    transcriptionSpeakersMulti: { de: 'Mehrere Sprecher', en: 'Several speakers' },
    transcriptionOptimizeSpeakers: { de: 'Sprecher per KI optimieren', en: 'Optimize speakers with AI' },

    // The queue
    transcriptionGroupName: { de: 'Transkript {n}', en: 'Transcript {n}' },
    transcriptionGroupAddFiles: { de: 'Dateien zu {name} hinzufügen', en: 'Add files to {name}' },
    transcriptionGroupDelete: { de: '{name} löschen', en: 'Delete {name}' },
    transcriptionGroupEmpty: {
        de: 'Noch keine Dateien. Füge sie mit „+“ hinzu oder ziehe sie auf die Fläche oben.',
        en: 'No files yet. Add them with “+” or drop them on the area above.',
    },
    transcriptionGroupAdd: { de: 'Weiteres Transkript hinzufügen', en: 'Add another transcript' },
    transcriptionDeleteGroupTitle: { de: 'Transkript löschen', en: 'Delete transcript' },
    transcriptionDeleteGroupConfirm: {
        de: '„{name}“ und alle seine Dateien werden gelöscht, auch auf dem Server.',
        en: '“{name}” and all its files are deleted, also from the server.',
    },
    transcriptionQueueTitle: { de: 'Dateiliste ({n})', en: 'File list ({n})' },
    transcriptionQueueTotal: { de: 'Dateigröße: {size} gesamt', en: 'File size: {size} total' },
    transcriptionStart: { de: 'Transkription starten', en: 'Start transcription' },
    transcriptionNothingToStart: {
        de: 'Alle Dateien sind schon gestartet. Füge weitere Dateien hinzu, um sie zu transkribieren.',
        en: 'All files are started already. Add more files to transcribe them.',
    },
    transcriptionPhaseReady: { de: 'Bereit', en: 'Ready' },
    transcriptionPhaseWaiting: { de: 'Wartet', en: 'Waiting' },
    transcriptionPhaseCreating: { de: 'Wird vorbereitet', en: 'Preparing' },
    transcriptionPhaseUploading: { de: 'Wird hochgeladen', en: 'Uploading' },
    transcriptionPhaseQueued: { de: 'In der Warteschlange', en: 'Queued' },
    transcriptionPhaseTranscribing: { de: 'Wird transkribiert', en: 'Transcribing' },
    transcriptionPhaseCompleted: { de: 'Fertig', en: 'Done' },
    transcriptionPhaseFailed: { de: 'Fehlgeschlagen', en: 'Failed' },
    transcriptionProgressNamed: { de: 'Fortschritt von {name}', en: 'Progress of {name}' },
    transcriptionRemoveNamed: { de: 'Datei {name} entfernen', en: 'Remove file {name}' },
    transcriptionRetryNamed: { de: 'Datei {name} erneut versuchen', en: 'Try file {name} again' },
    transcriptionDeleteTitle: { de: 'Transkriptionsauftrag löschen', en: 'Delete transcription job' },
    transcriptionDeleteConfirm: {
        de: 'Die Datei „{name}“ und ihr Auftrag werden auf dem Server gelöscht.',
        en: 'The file “{name}” and its job are deleted from the server.',
    },
    transcriptionDelete: { de: 'Löschen', en: 'Delete' },
    transcriptionDeleteFailed: {
        de: 'Die Datei konnte nicht gelöscht werden. Bitte versuche es erneut.',
        en: 'The file could not be deleted. Please try again.',
    },

    // Why a file failed
    transcriptionFailed: {
        de: 'Die Transkription ist fehlgeschlagen.',
        en: 'The transcription failed.',
    },
    transcriptionUploadInterrupted: {
        de: 'Der Upload wurde unterbrochen. Füge die Datei erneut hinzu.',
        en: 'The upload was interrupted. Add the file again.',
    },

    // The result
    transcriptionOpenResult: { de: 'Ergebnis öffnen', en: 'Open result' },
    transcriptionOpenResultNamed: { de: 'Ergebnis öffnen: {name}', en: 'Open result: {name}' },
    transcriptionResultBack: { de: 'Zurück zur Dateiliste', en: 'Back to the file list' },
    transcriptionResultNotReady: {
        de: 'Diese Transkription ist noch nicht fertig.',
        en: 'This transcription is not finished yet.',
    },
    transcriptionResultNotFound: {
        de: 'Diese Transkription wurde nicht gefunden. Sie ist vielleicht abgelaufen oder gelöscht worden.',
        en: 'This transcription was not found. It may have expired or been deleted.',
    },
    transcriptionResultFailed: {
        de: 'Das Ergebnis konnte nicht geladen werden.',
        en: 'The result could not be loaded.',
    },
    transcriptionResultReload: { de: 'Erneut laden', en: 'Reload' },
    transcriptionResultEmpty: { de: 'Das Transkript ist leer.', en: 'The transcript is empty.' },
    transcriptionAudioFailed: {
        de: 'Das Audio konnte nicht geladen werden. Der Text ist trotzdem verfügbar.',
        en: 'The audio could not be loaded. The text is still available.',
    },
    transcriptionTranscriptLabel: { de: 'Transkript', en: 'Transcript' },
    transcriptionUnknownSpeaker: { de: 'Unbekannt {n}', en: 'Unknown {n}' },
    transcriptionPlayBlock: { de: 'Ab {time} abspielen: {name}', en: 'Play from {time}: {name}' },
    transcriptionPauseBlock: { de: 'Pause', en: 'Pause' },
    transcriptionSeekTo: { de: 'Zu {time} springen', en: 'Jump to {time}' },
    transcriptionCopyBlock: { de: 'Beitrag von {name} kopieren', en: 'Copy the part of {name}' },
    transcriptionResultCardTitle: { de: 'KI-Transkript · Vorschau', en: 'AI transcript · Preview' },
    transcriptionTabPreview: { de: 'Vorschau', en: 'Preview' },
    transcriptionTabExport: { de: 'Export', en: 'Export' },
    transcriptionTabs: { de: 'Ansicht des Ergebnisses', en: 'View of the result' },
    transcriptionExportChoose: { de: 'Was möchtest du exportieren?', en: 'What do you want to export?' },
    transcriptionExportDocuments: { de: 'Dokumente', en: 'Documents' },
    transcriptionExportVideo: { de: 'Video', en: 'Video' },
    transcriptionExportData: { de: 'Daten', en: 'Data' },
    transcriptionExportSummary: { de: 'Zusammenfassung', en: 'Summary' },
    transcriptionExportSummaryHint: { de: 'Kernaussagen & Ergebnisse', en: 'Key points and results' },
    transcriptionTemplateLabel: { de: 'Vorlage', en: 'Template' },
    transcriptionTemplateChange: { de: 'Ändern', en: 'Change' },
    transcriptionTemplateNone: { de: 'Keine Vorlage verfügbar', en: 'No template available' },
    transcriptionTemplatesFailed: { de: 'Die Vorlagen konnten nicht geladen werden', en: 'The templates could not be loaded' },
    transcriptionTemplateDialogTitle: { de: 'Vorlage wählen', en: 'Choose a template' },
    transcriptionTemplateDialogHint: {
        de: 'Die Zusammenfassung wird nach der gewählten Vorlage erstellt.',
        en: 'The summary is written by the template you choose.',
    },
    transcriptionTemplateBuiltIn: { de: 'Standard', en: 'Built in' },
    transcriptionTemplateDelete: { de: 'Vorlage {name} löschen', en: 'Delete template {name}' },
    transcriptionTemplateDeleteTitle: { de: 'Vorlage löschen', en: 'Delete template' },
    transcriptionTemplateDeleteConfirm: { de: '„{name}“ wird gelöscht.', en: '“{name}” is deleted.' },
    transcriptionTemplateDeleteFailed: {
        de: 'Die Vorlage konnte nicht gelöscht werden.',
        en: 'The template could not be deleted.',
    },
    transcriptionSummaryEmptyTitle: { de: 'Noch keine Zusammenfassung', en: 'No summary yet' },
    transcriptionSummaryEmptyHint: {
        de: 'Wird nach deiner Vorlage „{name}“ erstellt.',
        en: 'Will be written by your template “{name}”.',
    },
    transcriptionSummaryCreate: { de: 'Zusammenfassung erstellen', en: 'Create summary' },
    transcriptionSummaryRecreate: { de: 'Neu erstellen', en: 'Create again' },
    transcriptionSummaryWillContain: { de: 'Das wird erstellt', en: 'What will be made' },
    transcriptionSummaryWorking: { de: 'Die Zusammenfassung wird erstellt …', en: 'Writing the summary…' },
    transcriptionSummaryFailed: {
        de: 'Die Zusammenfassung konnte nicht erstellt werden. Bitte versuche es erneut.',
        en: 'The summary could not be made. Please try again.',
    },
    transcriptionSummaryNotCreated: { de: 'Zusammenfassung noch nicht erstellt', en: 'Summary not created yet' },
    transcriptionExportFull: { de: 'Volltext-Transkript', en: 'Full transcript' },
    transcriptionExportFullHint: { de: 'Wort für Wort, mit Sprechern', en: 'Word for word, with speakers' },
    transcriptionExportSubtitles: { de: 'Untertitel', en: 'Subtitles' },
    transcriptionExportSubtitlesHint: { de: 'Für Video & Social', en: 'For video and social media' },
    transcriptionExportRaw: { de: 'Rohdaten (JSON)', en: 'Raw data (JSON)' },
    transcriptionExportRawHint: { de: 'Für eigene Tools & KI', en: 'For your own tools and AI' },
    transcriptionExportPreview: { de: 'Vorschau', en: 'Preview' },
    transcriptionExportDownloadAs: { de: 'Herunterladen als', en: 'Download as' },
    transcriptionExportChooseFormat: { de: 'Format wählen', en: 'Choose the format' },
    transcriptionExportFailed: { de: 'Die Datei konnte nicht erstellt werden.', en: 'The file could not be made.' },
    transcriptionExportDownload: { de: 'Als {format} herunterladen', en: 'Download as {format}' },
    transcriptionExportCopy: { de: 'Kopieren', en: 'Copy' },
    transcriptionSaveText: { de: 'Als Text speichern', en: 'Save as text' },
    transcriptionCopied: { de: 'Kopiert', en: 'Copied' },
    transcriptionCopyFailed: { de: 'Kopieren nicht möglich', en: 'Could not copy' },

    // The player of a file in the queue
    transcriptionPlayerPlay: { de: 'Abspielen', en: 'Play' },
    transcriptionPlayerPause: { de: 'Pause', en: 'Pause' },
    transcriptionPlayerSeek: { de: 'Position in {name}', en: 'Position in {name}' },
    transcriptionPlayerSeekUnnamed: { de: 'Position', en: 'Position' },
    transcriptionPlayerTime: { de: '{current} von {total}', en: '{current} of {total}' },
    transcriptionPlayerNoWaveform: {
        de: 'Die Wellenform ist nicht verfügbar.',
        en: 'The waveform is not available.',
    },
};
