import { useEffect, useMemo, useRef, useState } from 'react';
import { Upload } from 'lucide-react';
import {
    Button, Checkbox, Command, CommandEmpty, CommandInput, CommandItem, CommandList,
    Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Label,
    Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import {
    fetchAllLibraryFiles, notifyLibraryChanged, replaceLibraryFile, uploadLibraryFile,
    type LibraryFile, type ReplaceResult,
} from '../../hooks/useLibraryFiles';
import { fillTemplate } from '../../utils/sourceDisplay';
import { userErrorMessage } from '../../utils/userErrors';
import { formatRelative } from '../../utils/dates';
import { closeReplace, dismissOffer, resetVersionDialogs, useVersionDialogs, type VersionOffer } from './versionStore';

/**
 * The hosts of the two version dialogs (KI4JLU/Atlas#242), mounted once in
 * the app shell. A library file is immutable, so "replace" relinks: every
 * topic that uses the old file gets the new one (POST …/replace), and the
 * old one stays unless the user asks to delete it.
 */
export function VersionDialogs() {
    const { offers, replace } = useVersionDialogs();
    const { user } = useAuth();
    const userId = user?.id ?? '';
    // Another user (or none): nothing of the previous one may show.
    useEffect(() => { resetVersionDialogs(); }, [userId]);
    const offer = offers.find(o => o.ownerId === userId);
    // One dialog at a time: a manual replace first, upload suggestions wait.
    if (replace) return <ReplaceDialog key={replace.oldFile.id} />;
    return offer ? <UploadSuggestion key={offer.newFile.id} offer={offer} /> : null;
}

function useReplaceRunner() {
    const { t } = useTheme();
    const toast = useToast();
    return async (oldId: string, newId: string, deleteOld: boolean): Promise<boolean> => {
        let res: ReplaceResult;
        try {
            res = await replaceLibraryFile(oldId, newId, deleteOld);
        } catch (err) {
            toast.error(userErrorMessage(err, t));
            return false;
        }
        const done = res.relinked.filter(x => x.done).length;
        const queued = res.relinked.length - done;
        if (done) toast.success(fillTemplate(t('versionReplaced'), { n: done }));
        if (queued) toast.info(fillTemplate(t('versionReplacing'), { n: queued }));
        if (!res.relinked.length) toast.info(t('versionReplacedNoTopics'));
        if (res.skipped.length) toast.warning(fillTemplate(t('versionSkipped'), { n: res.skipped.length }));
        if (deleteOld && !res.deleteOldScheduled) toast.info(t('versionOldKept'));
        notifyLibraryChanged();
        return true;
    };
}

/** „Neue Version?" after an upload whose name matches an existing file's. Default: keep both. */
function UploadSuggestion({ offer }: { offer: VersionOffer }) {
    const { t, language } = useTheme();
    const run = useReplaceRunner();
    const [chosen, setChosen] = useState(offer.candidates[0].id);
    const [deleteOld, setDeleteOld] = useState(false);
    const [busy, setBusy] = useState(false);
    const older = offer.candidates.find(c => c.id === chosen) ?? offer.candidates[0];

    const doReplace = async () => {
        setBusy(true);
        const ok = await run(older.id, offer.newFile.id, deleteOld);
        setBusy(false);
        if (ok) dismissOffer(offer);
    };

    return (
        // Not closable while the replace runs: its result belongs to this offer.
        <Dialog open onOpenChange={(open) => { if (!open && !busy) dismissOffer(offer); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('versionOfferTitle')}</DialogTitle>
                    <DialogDescription>
                        {fillTemplate(t('versionOfferBody'), { name: offer.newFile.name, older: older.name })}
                    </DialogDescription>
                </DialogHeader>
                {offer.candidates.length > 1 && (
                    <div className="flex flex-col gap-1.5">
                        <Label htmlFor="version-offer-older">{t('versionOfferWhich')}</Label>
                        <Select value={chosen} onValueChange={setChosen}>
                            <SelectTrigger id="version-offer-older"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                {offer.candidates.map(c => (
                                    <SelectItem key={c.id} value={c.id}>{`${c.name} · ${formatRelative(c.createdAt, language)}`}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>
                )}
                <DeleteOldChoice id="version-offer-delete" name={older.name} checked={deleteOld} onCheckedChange={setDeleteOld} />
                <DialogFooter>
                    <Button type="button" variant="outline" disabled={busy} onClick={() => { void doReplace(); }}>
                        {t('versionReplaceThis')}
                    </Button>
                    <Button type="button" disabled={busy} onClick={() => dismissOffer(offer)}>{t('versionKeepBoth')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** „Durch neuere Version ersetzen": pick the newer library file (or upload it). */
function ReplaceDialog() {
    const { t, language } = useTheme();
    const toast = useToast();
    const { replace } = useVersionDialogs();
    const old = replace!.oldFile;
    const run = useReplaceRunner();
    const [files, setFiles] = useState<LibraryFile[] | null>(null);
    const [chosen, setChosen] = useState<string | null>(null);
    const [deleteOld, setDeleteOld] = useState(false);
    const [busy, setBusy] = useState(false);
    const uploadRef = useRef<HTMLInputElement>(null);

    useEffect(() => {
        let live = true;
        // Merged with what is already here: a file uploaded in the dialog
        // before this (older) list arrives stays listed and chosen.
        fetchAllLibraryFiles().then(
            list => { if (live) setFiles(prev => [...(prev ?? []).filter(p => !list.some(l => l.id === p.id)), ...list]); },
            () => { if (live) setFiles(prev => prev ?? []); },
        );
        return () => { live = false; };
    }, []);

    // Same extension first, then the rest; newest first within each.
    const options = useMemo(() => {
        const ext = (n: string) => (n.includes('.') ? n.split('.').pop()!.toLowerCase() : '');
        const mine = ext(old.name);
        return (files ?? []).filter(f => f.id !== old.id)
            .sort((a, b) => Number(ext(b.name) === mine) - Number(ext(a.name) === mine) || b.createdAt.localeCompare(a.createdAt));
    }, [files, old]);

    const chosenFile = (files ?? []).find(f => f.id === chosen);

    const upload = async (list: FileList | null) => {
        const file = list?.[0];
        if (!file) return;
        setBusy(true);
        try {
            const created = await uploadLibraryFile(file);
            setFiles(prev => [created, ...(prev ?? []).filter(f => f.id !== created.id)]);
            setChosen(created.id);
        } catch (err) {
            toast.error(userErrorMessage(err, t, { name: file.name }));
        }
        setBusy(false);
    };

    const doReplace = async () => {
        if (!chosen) return;
        setBusy(true);
        const ok = await run(old.id, chosen, deleteOld);
        setBusy(false);
        if (ok) closeReplace();
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open && !busy) closeReplace(); }}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('versionReplaceTitle')}</DialogTitle>
                    <DialogDescription>{fillTemplate(t('versionReplaceBody'), { name: old.name })}</DialogDescription>
                </DialogHeader>
                <Command className="border border-outline-variant" value={chosen ?? ''}>
                    <CommandInput placeholder={t('filesSearch')} />
                    <CommandList>
                        <CommandEmpty>{files === null ? t('loading') : t('filesNoMatch')}</CommandEmpty>
                        {options.map(f => (
                            <CommandItem
                                key={f.id}
                                value={f.id}
                                keywords={[f.name]}
                                onSelect={() => setChosen(f.id)}
                            >
                                <span className="truncate">{f.name}</span>
                                <span className="ms-auto shrink-0 text-xs text-on-surface-variant">{formatRelative(f.createdAt, language)}</span>
                            </CommandItem>
                        ))}
                    </CommandList>
                </Command>
                {/* eslint-disable-next-line design-system/no-raw-ui-elements -- hidden picker behind the upload button */}
                <input ref={uploadRef} type="file" hidden onChange={(e) => { void upload(e.target.files); e.target.value = ''; }} />
                <Button type="button" variant="ghost" size="sm" className="self-start" disabled={busy} onClick={() => uploadRef.current?.click()}>
                    <Upload aria-hidden="true" className="size-4" />
                    {t('versionUploadNew')}
                </Button>
                <DeleteOldChoice id="version-replace-delete" name={old.name} checked={deleteOld} onCheckedChange={setDeleteOld} />
                {/* The committed choice, spelled out: the list's highlight follows the keyboard. */}
                <p className="m-0 text-sm text-on-surface-variant" aria-live="polite">
                    {chosenFile ? fillTemplate(t('versionChosen'), { name: chosenFile.name }) : t('versionChooseHint')}
                </p>
                <DialogFooter>
                    <Button type="button" variant="outline" disabled={busy} onClick={closeReplace}>{t('cancel')}</Button>
                    <Button type="button" disabled={busy || !chosen} onClick={() => { void doReplace(); }}>{t('versionReplaceAction')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/**
 * „Danach löschen" with what it means for answers that cite the old file:
 * kept, they open the version they cited; deleted, they open the new one
 * (the swap records which copy took the old one's place).
 */
function DeleteOldChoice({ id, name, checked, onCheckedChange }: {
    id: string;
    name: string;
    checked: boolean;
    onCheckedChange: (checked: boolean) => void;
}) {
    const { t } = useTheme();
    return (
        <div className="flex flex-col gap-1">
            <div className="flex items-center gap-2">
                <Checkbox id={id} checked={checked} onCheckedChange={(v) => onCheckedChange(v === true)} aria-describedby={`${id}-hint`} />
                <Label htmlFor={id}>{fillTemplate(t('versionDeleteOld'), { name })}</Label>
            </div>
            <p id={`${id}-hint`} className="m-0 ps-6 text-sm text-on-surface-variant" aria-live="polite">
                {t(checked ? 'versionDeleteOldCitations' : 'versionKeepOldCitations')}
            </p>
        </div>
    );
}
