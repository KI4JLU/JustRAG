import { describe, expect, it } from 'vitest';
import { buildSourceRows, buildTree, fileIds, sortTree, type FileRow, type TopicInfo } from './filesModel';
import type { LibrarySource } from '../../hooks/useLibraryFiles';

const folder = (name: string, createdAt: string, fileCount: number): FileRow => ({
    id: name, kind: 'folder', folder: { id: name, name, createdAt }, children: [], fileCount,
});

const tree = [
    folder('B', '2026-03-01T00:00:00Z', 1),
    folder('A', '2026-01-01T00:00:00Z', 5),
    folder('C', '2026-02-01T00:00:00Z', 3),
];
const names = (rows: FileRow[]) => rows.map(r => r.id);

describe('sortTree folders', () => {
    it('sort by the same column as the files', () => {
        expect(names(sortTree(tree, { key: 'updated', dir: 'descending' }))).toEqual(['B', 'C', 'A']);
        expect(names(sortTree(tree, { key: 'updated', dir: 'ascending' }))).toEqual(['A', 'C', 'B']);
        expect(names(sortTree(tree, { key: 'size', dir: 'descending' }))).toEqual(['A', 'C', 'B']);
        expect(names(sortTree(tree, { key: 'name', dir: 'descending' }))).toEqual(['C', 'B', 'A']);
    });

    it('keep name order under the topics column', () => {
        expect(names(sortTree(tree, { key: 'topics', dir: 'descending' }))).toEqual(['A', 'B', 'C']);
    });
});

const src = (over: Partial<LibrarySource>): LibrarySource => ({
    kind: 'rss', key: 'https://hrz/rss', title: 'Aktuelles (HRZ)', createdAt: '2026-01-15T00:00:00Z', updatedAt: '2026-02-15T00:00:00Z',
    entryCount: 39, size: 900, kbs: [{ kbId: 'kb1', sourceId: 'f1' }, { kbId: 'gone', sourceId: 'f2' }], ...over,
});
const index = new Map<string, TopicInfo>([['kb1', { id: 'kb1', name: 'Web Sources', color: 'red', canRemove: true, canAdd: true }]]);
const OLDER = 'Crawled · {topic}';

describe('synced sources', () => {
    it('are one row each, named as the sources list names them, with every subscribing topic', () => {
        const rows = buildSourceRows([
            src({}),
            src({ kind: 'git', key: 'https://github.com/KI4JLU/JustRAG.git@main', url: 'https://github.com/KI4JLU/JustRAG.git', title: '' }),
            src({ kind: 'crawl', key: 'c1', url: 'https://www.uni-giessen.de/', title: '' }),
            src({ kind: 'crawl', key: 'topic:kb1', title: '', kbs: [{ kbId: 'kb1' }] }),
        ], index, 'Unbekannt', OLDER);
        expect(rows.map(r => r.id)).toEqual(['src:rss:https://hrz/rss', 'src:git:https://github.com/KI4JLU/JustRAG.git@main', 'src:crawl:c1', 'src:crawl:topic:kb1']);
        expect(rows.map(r => r.name)).toEqual(['Aktuelles (HRZ)', 'KI4JLU/JustRAG @ main', 'www.uni-giessen.de', 'Crawled · Web Sources']);
        expect(rows[0].topics.map(x => x.name)).toEqual(['Web Sources', 'Unbekannt']);
    });

    it('sit in their folder, sort with the files and are selectable', () => {
        const rows = buildSourceRows([src({ folderId: 'A' }), src({ key: 'other', title: 'Other', updatedAt: '2026-03-01T00:00:00Z' })], index, '?', OLDER);
        const tree = sortTree(buildTree([{ id: 'A', name: 'A', createdAt: '2026-01-01T00:00:00Z' }], [], rows), { key: 'updated', dir: 'descending' });
        expect(names(tree)).toEqual(['A', 'src:rss:other']);
        expect(tree[0].kind === 'folder' && tree[0].fileCount).toBe(1);
        expect(fileIds(tree)).toEqual(['src:rss:https://hrz/rss', 'src:rss:other']);
    });
});
