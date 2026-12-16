/**
 * The rows of the agent's Bash tool (agentchat_bash.go on the server): no
 * shell, only mkdir, ls, mv, cp, rm and pwd in the chat's workspace. The row says
 * what was done and to which path instead of showing a command line.
 */
export const BASH_TOOL = 'Bash';

/** Hands workspace files to the user (agentchat_sendfile.go on the server). */
export const SEND_FILE_TOOL = 'SendUserFile';

/** The paths a SendUserFile call names, as the stored step has them (sendFilePaths on the server). */
export function sendFileText(args: Record<string, unknown> | null): string {
    const files = Array.isArray(args?.files) ? args.files as unknown[] : [];
    return files.flatMap(f => (typeof f === 'string' && f.trim() ? [f.trim()] : [])).join(', ');
}

/**
 * A Bash call's verb-table key and its text: a call that only creates folders
 * (and lists them) is "Ordner angelegt" with the folders, one that only lists
 * is "Ordner aufgelistet", one that only deletes "Dateien gelöscht". Everything else shows its commands.
 */
export function bashRow(command: string | undefined): { verb: string; text?: string } {
    if (!command) return { verb: BASH_TOOL };
    // A separator inside quotes is part of a name; a quote the cut left open runs to the end.
    // The server ignores these two redirects (harmlessRedirect).
    const plain = command.replace(/('[^']*(?:'|$)|"[^"]*(?:"|$))|(^|[\s;&])2>(?:\/dev\/null|&1)(?=[\s;&]|$)/g, (_, quoted, before) => quoted ?? before);
    const commands = (plain.match(/(?:[^;&\n'"]|'[^']*(?:'|$)|"[^"]*(?:"|$))+/g) ?? []).map(c => c.trim()).filter(Boolean);
    // The stored text is cut at 200 bytes: the last command can be a fragment of its name.
    if (commands.length > 1 && /^\S*…$/.test(commands[commands.length - 1])) commands.pop();
    const changes = commands.filter(c => !/^(ls|pwd)(\s|$)/.test(c));
    if (changes.length === 0) return { verb: `${BASH_TOOL}:ls`, text: commands.map(c => c.replace(/^(ls|pwd)(\s+-\w+)*\s*/, '')).filter(Boolean).join(', ') || undefined };
    if (changes.every(c => /^rm\s/.test(c))) return { verb: `${BASH_TOOL}:rm`, text: changes.map(c => c.replace(/^rm(\s+-\w+)*\s+/, '')).join(', ') };
    if (!changes.every(c => /^mkdir\s/.test(c))) return { verb: BASH_TOOL, text: command };
    return { verb: `${BASH_TOOL}:mkdir`, text: changes.map(c => c.replace(/^mkdir(\s+-p)*\s+/, '')).join(', ') };
}
