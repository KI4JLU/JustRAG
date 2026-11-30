/**
 * Appends the "text was cut" note to a preview the server truncated (a large
 * spreadsheet's rendered sheets past the size cap): as an italic line for
 * Markdown, a plain one for text.
 */
export function withTruncationNote(text: string, truncated: boolean, markdown: boolean, note: string): string {
    if (!truncated) return text;
    return `${text}\n\n${markdown ? `*${note}*` : note}`;
}
