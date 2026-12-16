import axios from 'axios';
import { API_BASE_URL } from '../../api';
import type { MessageAttachment } from '../../types';
import { triggerDownload } from '../../utils/exportAnswer';

export function libraryFileUrl(id: string, route: 'download' | 'text') {
  return `${API_BASE_URL}/api/library/files/${encodeURIComponent(id)}/${route}`;
}

/** Saves a file of an answer under the name the answer gives it. */
export async function downloadAnswerFile(file: MessageAttachment) {
  const { data } = await axios.get<Blob>(libraryFileUrl(file.userFileId, 'download'), { responseType: 'blob' });
  triggerDownload(data, file.name);
}
