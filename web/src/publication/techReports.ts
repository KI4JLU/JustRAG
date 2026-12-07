import axios from 'axios';
import { API_BASE_URL } from '../api';
import type { TechnicalKind } from '../types';
import type { FeedbackSnapshot } from './api';

const base = `${API_BASE_URL}/api/admin/tech-reports`;

export type TechStatus = 'new' | 'reviewing' | 'resolved';
export type TechFilter = 'open' | 'resolved' | 'all';

export interface TechReport {
    id: string;
    comment?: string;
    kbTitle?: string;
    roleId?: string;
    reporterName?: string;
    durationMs?: number;
    reportedAt: string;
}

export interface TechGroup {
    id: string;
    kind: TechnicalKind;
    model: string;
    errorCode?: string;
    status: TechStatus;
    note?: string;
    issueUrl?: string;
    comment?: string;
    kbTitle?: string;
    reportedAt: string;
    count: number;
}

export async function fetchTechReportCount() {
    const { data } = await axios.get<{ count: number }>(`${base}/count`);
    return data.count;
}

export async function fetchTechReports(params: { status: TechFilter; kind: string; model: string; days: string; offset: number }, signal: AbortSignal) {
    const { data } = await axios.get<{ groups: TechGroup[]; models: string[]; more: boolean }>(base, { params, signal });
    return data;
}

export async function fetchTechGroup(id: string, signal: AbortSignal) {
    const { data } = await axios.get<{ group: TechGroup; reports: TechReport[] }>(`${base}/${id}`, { signal });
    return data;
}

export async function saveTechGroup(id: string, body: { status: TechStatus; note: string; issueUrl: string }) {
    await axios.patch(`${base}/${id}`, body);
}

export async function fetchTechSnapshot(group: string, report: string, signal: AbortSignal) {
    const { data } = await axios.get<FeedbackSnapshot>(`${base}/${group}/reports/${report}/snapshot`, { signal });
    return data;
}
