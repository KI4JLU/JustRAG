import { describe, expect, it } from 'vitest';
import { chatRowIconKey } from './historyIcons';

describe('chatRowIconKey', () => {
    it('gives every public topic the Entdecken icon, joined or not', () => {
        expect(chatRowIconKey({ kbVisibility: 'public' }, 'shared-topics')).toBe('discover');
        expect(chatRowIconKey({ kbVisibility: 'public' }, 'discover')).toBe('discover');
    });

    it('keeps the overview icon for private topics', () => {
        expect(chatRowIconKey({ kbVisibility: 'private' }, 'shared-topics')).toBe('shared-topics');
        expect(chatRowIconKey({ kbVisibility: 'private' }, 'my-topics')).toBe('my-topics');
    });
});
