import { describe, expect, it } from 'vitest';
import { ToolStepTracker } from '../../chatTurns/toolSteps';
import { agentStepsTranslations } from '../../i18n/translations.agentSteps';
import type { TrajectoryEvent } from '../../types';
import { buildSteps, groupSteps, summarizeSteps } from './buildSteps';
import { bashRow } from './workspaceSteps';

const de = (key: string) => (agentStepsTranslations as Record<string, { de: string }>)[key]?.de ?? key;
const call = (id: string, tool: string, query?: string, outcome = 'agent_tool_call_result'): TrajectoryEvent[] => [
    { stage: 'decision', decision: 'agent_tool_call', reason: tool, tool_call_id: id, ...(query ? { query } : {}) },
    { stage: 'decision', decision: outcome, reason: tool, tool_call_id: id },
];

describe('bashRow', () => {
    it.each([
        ['mkdir -p research_notes/mensa reports', 'Bash:mkdir', 'research_notes/mensa reports'],
        ['mkdir a && mkdir -p b/c && ls', 'Bash:mkdir', 'a, b/c'],
        ['ls -la notes', 'Bash:ls', 'notes'],
        ['rm -rf notes/a && rm b.md', 'Bash:rm', 'notes/a, b.md'],
        ['mkdir a && rm b', 'Bash', 'mkdir a && rm b'],
        ['rm -rf notes 2>&1', 'Bash:rm', 'notes'],
        ['ls a 2>/dev/null; ls "b 2>&1"', 'Bash:ls', 'a, "b 2>&1"'],
        ['ls; pwd', 'Bash:ls', undefined],
        ['mkdir a && mv b a', 'Bash', 'mkdir a && mv b a'],
        ['mkdir a && mkdi…', 'Bash:mkdir', 'a'],
        ["mkdir 'a b'", 'Bash:mkdir', "'a b'"],
        ["ls 'x;mkdir y'", 'Bash:ls', "'x;mkdir y'"],
        ['ls a && ls "b c"', 'Bash:ls', 'a, "b c"'],
        ['ls a; mv "b; c" d', 'Bash', 'ls a; mv "b; c" d'],
        ['ls a; ls "b c…', 'Bash:ls', 'a, "b c…'],
        [undefined, 'Bash', undefined],
    ])('%s', (command, verb, text) => {
        expect(bashRow(command)).toEqual({ verb, text });
    });
});

describe('workspace rows', () => {
    it('name the action and the path, group alike calls and count them', () => {
        const steps = buildSteps([
            ...call('1', 'Bash', 'mkdir -p notes/a'), ...call('2', 'Bash', 'mkdir notes/b'), ...call('3', 'Bash', 'ls -R'),
            ...call('4', 'Write', 'notes/a/x.md'), ...call('5', 'Write', 'notes/b/y.md'), ...call('6', 'Edit', 'notes/a/x.md'),
            ...call('7', 'Bash', undefined, 'agent_tool_call_failed'),
        ], undefined, de);
        expect(steps.map(s => [s.title, s.summary])).toEqual([
            ['Ordner angelegt', '„notes/a“'], ['Ordner angelegt', '„notes/b“'], ['Ordner aufgelistet', undefined],
            ['Datei geschrieben', '„notes/a/x.md“'], ['Datei geschrieben', '„notes/b/y.md“'], ['Datei bearbeitet', '„notes/a/x.md“'],
            ['Ordnen der Dateien fehlgeschlagen', undefined],
        ]);
        expect(groupSteps(steps, de).map(s => s.title)).toEqual([
            'Ordner angelegt (2×)', 'Ordner aufgelistet', 'Datei geschrieben (2×)', 'Datei bearbeitet', 'Ordnen der Dateien fehlgeschlagen',
        ]);
        expect(summarizeSteps(steps, de)).toBe('7 Werkzeuge genutzt');
    });

    // Oracle: TestAgentSendsWorkspaceFile on the server — the stored step's query.
    it('a file handed to the user names its paths, live as stored', () => {
        const tracker = new ToolStepTracker();
        let steps: TrajectoryEvent[] = [];
        for (const e of [{ type: 'TOOL_CALL_START', toolCallName: 'SendUserFile' }, { type: 'TOOL_CALL_ARGS', delta: '{"caption":"x","files":[" reports/a b.md ",3,"","c.csv"]}' }, { type: 'TOOL_CALL_END' }]) {
            steps = tracker.receive({ ...e, toolCallId: 's' }, steps) ?? steps;
        }
        expect(steps).toEqual([{ stage: 'decision', decision: 'agent_tool_call', reason: 'SendUserFile', tool_call_id: 's', query: 'reports/a b.md, c.csv' }]);
        expect(buildSteps(call('s', 'SendUserFile', 'reports/a.md'), undefined, de)[0]).toMatchObject({ title: 'Datei übergeben', summary: '„reports/a.md“' });
    });

    // Oracle: TestWorkspaceCallsShowNoContent on the server — the reduced arguments and the stored step of the same call.
    it('a live row reads like the stored one', () => {
        const tracker = new ToolStepTracker();
        const live = (tool: string, args: string) => {
            let steps: TrajectoryEvent[] = [];
            for (const e of [{ type: 'TOOL_CALL_START', toolCallName: tool }, { type: 'TOOL_CALL_ARGS', delta: args }, { type: 'TOOL_CALL_END' }]) {
                steps = tracker.receive({ ...e, toolCallId: 'c1' }, steps) ?? steps;
            }
            return steps;
        };
        const stored = (reason: string, query?: string) => [{ stage: 'decision', decision: 'agent_tool_call', reason, tool_call_id: 'c1', ...(query ? { query } : {}) }];
        expect(live('Write', '{"file_path":"notes/a.md"}')).toEqual(stored('Write', 'notes/a.md'));
        expect(live('Edit', JSON.stringify({ file_path: 'ü'.repeat(100) + '…' }))).toEqual(stored('Edit', 'ü'.repeat(100) + '…'));
        expect(live('Bash', '{"command":"mkdir -p notes/x"}')).toEqual(stored('Bash', 'mkdir -p notes/x'));
        expect(live('Bash', '{}')).toEqual(stored('Bash'));
        expect(live('Write', '{}')).toEqual(stored('Write'));
    });
});
