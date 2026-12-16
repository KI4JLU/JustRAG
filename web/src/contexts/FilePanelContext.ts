import { createContext, useContext } from 'react';
import type { MessageAttachment } from '../types';

export interface FilePanelApi {
    /** The file the side panel shows. */
    openFile: MessageAttachment | null;
    /** Shows a file of an answer beside the chat, or in its viewer when the panel cannot (a PDF, an image). */
    open: (file: MessageAttachment) => void;
}

/** Provided by a chat with a side panel; absent elsewhere, where a file can only be downloaded. */
export const FilePanelContext = createContext<FilePanelApi | null>(null);

export function useFilePanel(): FilePanelApi | null {
    return useContext(FilePanelContext);
}
