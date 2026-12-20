import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, within, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import AdminAgentTab from './AdminAgentTab';
import { translations } from '../../i18n/translations';
import { controlByRowLabel, labelledControls } from '../../test/labelledControls';

/* ---------------------------------------------------------------------------
 * This suite exists because of the design-system migration of this file (board
 * card KI-691): the 143 settings rows were rebuilt on the DS Form composition,
 * which moved the id/label pairing from 143 hand-written `id`/`htmlFor` pairs
 * to <FormControl>'s injected id, and moved the 56 booleans from a native
 * <input type="checkbox"> (`e.target.checked`) to a Radix <Checkbox>
 * (`onCheckedChange`). There was no test on this file before, so the two
 * claims that migration rests on — "the pairing is now correct by
 * construction" and "the write into site_configs is unchanged" — had no
 * oracle. These tests are that oracle.
 *
 * Each test names its own oracle. None of them asserts a value that this
 * component produced.
 * ------------------------------------------------------------------------- */

const tMock = (key: string) => {
    const entry = translations[key as keyof typeof translations];
    return entry ? entry.en : key;
};
const themeMock = { t: tMock };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));

// useReducedMotion calls window.matchMedia, which jsdom does not implement
// (same treatment as Login.test.tsx / WorkflowCanvas.test.tsx).
vi.mock('../../hooks/useReducedMotion', () => ({
    useReducedMotion: () => false,
    getMotionProps: () => ({}),
}));

// Metrics fetch on mount and have their own suite.
vi.mock('./AdminAgentMetricsCard', () => ({ default: () => <div data-testid="metrics-card" /> }));

const STORAGE_KEY = 'admin-agent-sections-open-v1';

/**
 * Renders the tab with every accordion section expanded (the component seeds
 * `openMap` from localStorage), and with real state so a control's write is
 * observable. `latest()` returns the current site_configs record.
 */
/**
 * A labelled field, found through its row's label. ORACLE as with getByLabelText — the
 * visible label names the control — but without its cost: getByLabelText scans every
 * `aria-labelledby` in this tab's ~180 controls, ~1.9 s per call locally and past the 15 s
 * test timeout on CI.
 */
const fieldByLabel = controlByRowLabel;

function renderTab(initial: Record<string, string> = {}) {
    const seen: { configs: Record<string, string> } = { configs: initial };

    function Harness() {
        const [siteConfigs, setSiteConfigs] = useState<Record<string, string>>(initial);
        seen.configs = siteConfigs;
        return (
            <AdminAgentTab
                siteConfigs={siteConfigs}
                setSiteConfigs={setSiteConfigs}
                onSubmit={e => e.preventDefault()}
            />
        );
    }

    const result = render(<Harness />);
    return { ...result, latest: () => seen.configs };
}

/** Every section id in SECTION_CONFIGS, so localStorage can expand them all. */
const SECTION_IDS = [
    'general', 'hybrid', 'reranker', 'topn', 'compression', 'queryEnh', 'crag',
    'graph', 'multistep', 'conversation', 'attachments', 'corpusTable', 'compare', 'teams',
    'longmem', 'validation', 'ingestion', 'observability', 'publication', 'tabular',
    'dateAware', 'syncWindow', 'evalSchedule',
];

/**
 * A real in-memory Storage, installed fresh per test — the same treatment as
 * HomeView.test.tsx, and for the same reason: jsdom's localStorage differs
 * between local and CI (locally it is a bare object with no getItem/setItem),
 * so without this the tab's `openMap` persistence is either untested or leaks
 * between tests depending on the machine.
 */
function memoryStorage(): Storage {
    const map = new Map<string, string>();
    return {
        get length() { return map.size; },
        key: (i: number) => Array.from(map.keys())[i] ?? null,
        getItem: (k: string) => (map.has(k) ? map.get(k)! : null),
        setItem: (k: string, v: string) => { map.set(k, String(v)); },
        removeItem: (k: string) => { map.delete(k); },
        clear: () => { map.clear(); },
    } as Storage;
}

beforeEach(() => {
    const storage = memoryStorage();
    storage.setItem(
        STORAGE_KEY,
        JSON.stringify(Object.fromEntries(SECTION_IDS.map(id => [id, true]))),
    );
    vi.stubGlobal('localStorage', storage);
});

describe('AdminAgentTab — label/control pairing', () => {
    it('leaves the MCP registry and code execution settings on their own page', () => {
        renderTab();
        expect(screen.queryByText(tMock('admMcpTitle'))).toBeNull();
        expect(screen.queryByText(tMock('chatCodeExecEnabled'))).toBeNull();
    });

    it('resolves every row label to the control it names', () => {
        // ORACLE: WAI-ARIA's accessible-name computation (test/labelledControls.ts): each
        // control's `aria-labelledby` must resolve to a label with text. Before the
        // migration this held only because 143 hand-written id/htmlFor pairs happened to
        // agree; now the row injects the ids, and this asserts the result.
        const { container } = renderTab();

        const { controls, broken } = labelledControls(container);
        expect(controls.length).toBeGreaterThan(140);
        expect(broken).toEqual([]);
    });

    it('leaves no aria-describedby pointing at a missing element', () => {
        // ORACLE: WAI-ARIA — an aria-describedby IDREF must resolve. The DS
        // FormControl sets it unconditionally, so a row rendered WITHOUT help
        // text has to clear it; that is what FieldRow's describedBy() does and
        // this is the check on it.
        const { container } = renderTab();

        const dangling = Array.from(container.querySelectorAll('[aria-describedby]'))
            .flatMap(el =>
                el
                    .getAttribute('aria-describedby')!
                    .split(/\s+/)
                    .filter(id => id && !container.querySelector(`[id="${CSS.escape(id)}"]`))
                    .map(id => `${el.tagName.toLowerCase()} -> #${id}`),
            );

        expect(dangling).toEqual([]);
    });
});

describe('AdminAgentTab — control census', () => {
    it('renders one control per settings row, of the right kind', () => {
        // ORACLE: a census of the PRE-migration source file, taken with grep
        // before any edit and recorded on card KI-691:
        //   142 raw <input> = 56 type="checkbox" + 72 type="number" + 14 type="text"
        //     (of the 14 text inputs, 13 are settings rows and 1 is the
        //      section filter field at the top of the tab)
        //   +   2 raw <select>
        // The migration must preserve that count exactly: a checkbox silently
        // dropped, or a row duplicated, changes these numbers. They come from
        // a different artifact (the old file) than the code under test.
        //
        // RE-CENSUSED at the upstream merge (Lutzi92/JustRAG 8865c0cf), with the
        // same grep over UPSTREAM's still-raw AdminAgentTab.tsx: 60 checkbox,
        // 92 number, 18 text (17 rows + the filter field), 5 <select>,
        // 3 <textarea> — the Wave 3–7 settings, minus the removed
        // bm25_tiered_boost / tabular_semantic_* rows.
        //
        // RE-CENSUSED again with the same grep over upstream's raw file after
        // its docling formula-enrichment commit (9538403d): 61 checkbox (+1,
        // docling_formula_enrichment_enabled), every other count unchanged.
        //
        // PLUS ONE OF OUR OWN, not in upstream's file: the
        // chat_web_search_enabled checkbox (the admin gate for the composer's
        // web-search toggle; upstream ships the backend key without a UI row).
        // The code_exec setting moved to the MCP page, leaving 61 checkboxes here.
        //
        // +3 number rows for the chat-attachments section (context share,
        // fallback context window, max attachments per message): 95.
        // +1 for the max file size per attachment (MB): 96.
        // +5 for the publication thresholds (Veröffentlichung von Themen): 101.
        //
        // Document-check agent mode (attachments section): +1 checkbox (63), and +1 number for the
        // token limit of the inlined rules (102). Agent mode for questions: +1 checkbox (64).
        const { container } = renderTab();

        // Radix Checkbox renders role="checkbox" on a <button>, plus a hidden
        // bubble <input> for native form submission — count the ARIA role.
        expect(container.querySelectorAll('[role="checkbox"]')).toHaveLength(63);

        // Radix Select's trigger is role="combobox".
        expect(container.querySelectorAll('[role="combobox"]')).toHaveLength(5);

        expect(container.querySelectorAll('input[type="number"]')).toHaveLength(102);
        // agent_team_router_model is gone with the agent teams (#192).
        expect(container.querySelectorAll('input[type="text"]')).toHaveLength(17);
        expect(container.querySelectorAll('textarea')).toHaveLength(3);
    });

    it('keeps every raw <button> out of the tab except the DS ones', () => {
        // ORACLE: the design-system rule this card burns down — the file's 146
        // entries (142 inputs + 4 buttons) leave web/eslint-suppressions.json.
        // The 4 old raw buttons were: the 20 section toggles (one component),
        // expand-all, collapse-all and submit. Every <button> in the tree must
        // now come from the DS, which is observable as the DS Button's base
        // class (`rounded-action`), a Radix control's role, or the DS Collapsible
        // trigger's data-slot (the section headers).
        const { container } = renderTab();

        const strays = Array.from(container.querySelectorAll('button')).filter(b => {
            if (b.getAttribute('role') === 'checkbox') return false; // DS Checkbox
            if (b.getAttribute('role') === 'combobox') return false; // DS SelectTrigger
            if (b.getAttribute('data-slot') === 'collapsible-trigger') return false; // DS Collapsible: the section headers
            return !b.className.split(/\s+/).includes('rounded-action'); // DS Button
        });

        expect(strays.map(b => b.textContent?.trim())).toEqual([]);
    });
});

describe('AdminAgentTab — section headers', () => {
    it('toggle their section and carry no press animation', async () => {
        // ORACLE: WAI-ARIA's disclosure pattern (aria-expanded flips, the body appears and goes),
        // and the developer's report of 2026-10-26: a full-width header built as a DS Button shrank
        // while pressed (`active:scale-95`) and felt squishy, so the header must not carry that class.
        renderTab();
        const header = screen.getByRole('button', { name: tMock('agentSectionGeneral') });
        const wasOpen = header.getAttribute('aria-expanded') === 'true';
        expect(screen.queryByText(tMock('defaultTopK')) !== null).toBe(wasOpen);

        await userEvent.click(header);
        expect(header).toHaveAttribute('aria-expanded', String(!wasOpen));
        expect(screen.queryByText(tMock('defaultTopK')) !== null).toBe(!wasOpen);

        expect(header.className).not.toMatch(/active:scale/);
    });
});

describe('AdminAgentTab — bindings survive the migration', () => {
    it("writes 'true'/'false' strings when a boolean row is toggled", async () => {
        // ORACLE: the site_config wire contract. site_configs is a
        // Record<string,string> POSTed verbatim to /api/site-config, and the
        // Go backend reads booleans as the strings 'true'/'false' (see the
        // flag tables in CLAUDE.md). The handler shape changed here —
        // `onChange={e => … e.target.checked …}` became
        // `onCheckedChange={checked => …}` — so this asserts the *stored
        // value*, which the backend defines, not the handler.
        const { latest } = renderTab({ crag_enabled: 'false' });

        const checkbox = screen.getByRole('checkbox', { name: tMock('cragEnabled') });
        expect(checkbox).toHaveAttribute('aria-checked', 'false');

        await userEvent.click(checkbox);
        expect(latest().crag_enabled).toBe('true');

        await userEvent.click(screen.getByRole('checkbox', { name: tMock('cragEnabled') }));
        expect(latest().crag_enabled).toBe('false');
    });

    it('reads and writes chat_web_search_enabled, off by default', async () => {
        // ORACLE: API.md — `chat_web_search_enabled` is the admin gate for
        // per-turn web search, off by default; the backend reads it from
        // site_configs, which this form POSTs verbatim. Absent must read as
        // off, and a toggle must store the strings 'true'/'false'.
        const { latest } = renderTab({});

        const checkbox = screen.getByRole('checkbox', { name: tMock('chatWebSearchEnabled') });
        expect(checkbox).toHaveAttribute('aria-checked', 'false');

        await userEvent.click(checkbox);
        expect(latest().chat_web_search_enabled).toBe('true');

        await userEvent.click(screen.getByRole('checkbox', { name: tMock('chatWebSearchEnabled') }));
        expect(latest().chat_web_search_enabled).toBe('false');
    });

    it('shows chat_web_search_enabled ticked exactly when the composer offers web search', () => {
        // ORACLE: the composer's rule (card acceptance item 4): the toggle is
        // shown only for the string 'true'. The admin box must agree, or an
        // admin sees "on" while users see nothing — so '1' reads as off here,
        // unlike the legacy '1' of the older booleans below.
        renderTab({ chat_web_search_enabled: 'true' });
        expect(screen.getByRole('checkbox', { name: tMock('chatWebSearchEnabled') })).toHaveAttribute('aria-checked', 'true');
    });

    it('does not show chat_web_search_enabled ticked for "1"', () => {
        renderTab({ chat_web_search_enabled: '1' });
        expect(screen.getByRole('checkbox', { name: tMock('chatWebSearchEnabled') })).toHaveAttribute('aria-checked', 'false');
    });

    it('reads and writes chat_topic_agent_enabled, off by default', async () => {
        // ORACLE: docs/feature-reference.md — the global default is off, a topic overrides it, and
        // the backend reads the strings 'true'/'false' from site_configs.
        const { latest } = renderTab({});

        const checkbox = screen.getByRole('checkbox', { name: tMock('chatTopicAgentEnabled') });
        expect(checkbox).toHaveAttribute('aria-checked', 'false');

        await userEvent.click(checkbox);
        expect(latest().chat_topic_agent_enabled).toBe('true');

        await userEvent.click(screen.getByRole('checkbox', { name: tMock('chatTopicAgentEnabled') }));
        expect(latest().chat_topic_agent_enabled).toBe('false');
    });

    it.each([['true', 'true'], ['1', 'true'], ['false', 'false']])('shows chat_topic_agent_enabled "%s" as %s', (stored, checked) => {
        // ORACLE: the backend's ParseBool (internal/siteconfig/reader.go) reads 'true' and '1' as on.
        renderTab({ chat_topic_agent_enabled: stored });
        expect(screen.getByRole('checkbox', { name: tMock('chatTopicAgentEnabled') })).toHaveAttribute('aria-checked', checked);
    });

    it('reads and writes chat_topic_agent_questions_enabled, off by default', async () => {
        // ORACLE: go-backend/internal/siteconfig/registry.go — default off, global with a per-topic
        // override, stored as the strings 'true'/'false'; independent of chat_topic_agent_enabled.
        const { latest } = renderTab({});

        const checkbox = screen.getByRole('checkbox', { name: tMock('chatTopicAgentQuestionsEnabled') });
        expect(checkbox).toHaveAttribute('aria-checked', 'false');

        await userEvent.click(checkbox);
        expect(latest().chat_topic_agent_questions_enabled).toBe('true');
        expect(latest().chat_topic_agent_enabled).toBeUndefined();

        await userEvent.click(screen.getByRole('checkbox', { name: tMock('chatTopicAgentQuestionsEnabled') }));
        expect(latest().chat_topic_agent_questions_enabled).toBe('false');
    });

    it.each([['true', 'true'], ['1', 'true'], ['false', 'false']])('shows chat_topic_agent_questions_enabled "%s" as %s', (stored, checked) => {
        // ORACLE: the backend's ParseBool (internal/siteconfig/reader.go) reads 'true' and '1' as on.
        renderTab({ chat_topic_agent_questions_enabled: stored });
        expect(screen.getByRole('checkbox', { name: tMock('chatTopicAgentQuestionsEnabled') })).toHaveAttribute('aria-checked', checked);
    });

    it('accepts the legacy "1" as checked without rewriting it until toggled', async () => {
        // ORACLE: the pre-migration predicate, read off the old source:
        // `checked={siteConfigs.crag_enabled === 'true' || siteConfigs.crag_enabled === '1'}`.
        // '1' is a value older deployments have in the table, so it must still
        // read as on.
        const { latest } = renderTab({ crag_enabled: '1' });

        const checkbox = screen.getByRole('checkbox', { name: tMock('cragEnabled') });
        expect(checkbox).toHaveAttribute('aria-checked', 'true');
        expect(latest().crag_enabled).toBe('1');
    });

    it('stores a number field as the raw string the user typed', async () => {
        // ORACLE: same wire contract — site_configs values are strings, and
        // `e.target.value` is a string. A DS Input that coerced to a number
        // would break the POST body's type.
        //
        // fireEvent.change rather than userEvent.clear + type: the row reads
        // `siteConfigs.default_top_k || '5'`, so the empty intermediate state
        // that clear() produces is immediately replaced by the default again
        // and the subsequent keystrokes append to it ("512"). That `||`
        // fallback is pre-existing behaviour, untouched by this migration —
        // it is just not what this test is about.
        const { latest } = renderTab({ default_top_k: '5' });

        const field = fieldByLabel(tMock('defaultTopK'));
        expect(field).toHaveValue(5); // jsdom reports number inputs numerically

        fireEvent.change(field, { target: { value: '12' } });

        expect(latest().default_top_k).toBe('12');
        expect(typeof latest().default_top_k).toBe('string');
        expect(fieldByLabel(tMock('defaultTopK'))).toHaveValue(12);
    }, 15000);

    it('keeps the min/max/step validation attributes on the control', () => {
        // ORACLE: the pre-migration source, which set min="1" max="50" on this
        // row. The attributes have to survive FormControl's Slot merge — a
        // Slot that dropped unknown props would silently remove the browser's
        // range validation.
        renderTab();
        const field = fieldByLabel(tMock('defaultTopK'));
        expect(field).toHaveAttribute('min', '1');
        expect(field).toHaveAttribute('max', '50');
    });
});

describe('AdminAgentTab — conditional disabling', () => {
    it('disables a dependent field while its gate is off, through FormControl', async () => {
        // ORACLE: the pre-migration source — `disabled={!isCragEnabled}` on the
        // crag_min_relevant_chunks row. 39 rows depend on this passing through
        // FormControl's Slot, so it is worth one assertion.
        const { latest } = renderTab({ crag_enabled: 'false' });
        const minChunks = () => fieldByLabel(tMock('cragMinRelevantChunks'));

        expect(minChunks()).toBeDisabled();

        const gate = fieldByLabel(tMock('cragEnabled'));
        expect(gate).toHaveAttribute('role', 'checkbox');
        await userEvent.click(gate);
        expect(latest().crag_enabled).toBe('true');
        expect(minChunks()).toBeEnabled();
    });

    it('dims a disabled checkbox row and marks the control disabled', () => {
        // ORACLE: the pre-migration source — the
        // chat_corpus_table_router_llm_enabled row carried
        // `disabled={!isCorpusTableEnabled}` on the checkbox itself.
        renderTab({ chat_corpus_table_enabled: 'false' });
        expect(
            screen.getByRole('checkbox', { name: tMock('chatCorpusTableRouterLlmEnabled') }),
        ).toBeDisabled();
    });
});

describe('AdminAgentTab — accordion and filter', () => {
    it('marks each section header as a disclosure, not a toggle button', () => {
        // ORACLE: the ARIA authoring practices' disclosure pattern —
        // aria-expanded, and NOT aria-pressed (which would make the control
        // claim to be both a toggle button and a disclosure). The DS ghost
        // variant styles on aria-pressed, so this pins the deliberate choice
        // to keep aria-expanded and drive the visual state off data-state.
        renderTab();

        const headers = screen.getAllByRole('button', { expanded: true });
        expect(headers).toHaveLength(SECTION_IDS.length);
        for (const h of headers) {
            expect(h).not.toHaveAttribute('aria-pressed');
            expect(h).toHaveAttribute('data-state', 'open');
        }
    });

    it('collapses and expands every section from the toolbar', async () => {
        renderTab();
        await userEvent.click(screen.getByRole('button', { name: tMock('agentCollapseAll') }));
        expect(screen.queryAllByRole('button', { expanded: true })).toHaveLength(0);

        await userEvent.click(screen.getByRole('button', { name: tMock('agentExpandAll') }));
        expect(screen.getAllByRole('button', { expanded: true })).toHaveLength(SECTION_IDS.length);
    });

    it('gives the filter field an accessible name, not just a placeholder', async () => {
        // ORACLE: WCAG 2.5.3 / the DS Input contract — `leadingIcon` is
        // documented as decorative ("the accessible name still comes from a
        // Label/aria-label"), and the old field had neither. A placeholder is
        // not an accessible name.
        renderTab();
        const filter = screen.getByRole('textbox', { name: tMock('agentFilterPlaceholder') });

        await userEvent.type(filter, 'raptor');
        const headers = screen.getAllByRole('button', { expanded: true });
        expect(headers).toHaveLength(1);
        expect(headers[0]).toHaveTextContent(tMock('agentSectionIngestion'));
    });
});

describe('AdminAgentTab — select rows', () => {
    it('shows the current value on the trigger and offers every option', async () => {
        // ORACLE: the pre-migration <option> list, read off the old source:
        // neighbors / ppr / paths for chat_graph_routing_path_mode, defaulting
        // to 'neighbors'.
        renderTab({ chat_graph_routing_path_mode: 'ppr' });

        const trigger = screen.getByRole('combobox', { name: tMock('chatGraphRoutingPathMode') });
        expect(trigger).toHaveTextContent(tMock('chatGraphRoutingPathModePPR'));
    });

    it('defaults to the same value the native select defaulted to', () => {
        renderTab({});
        expect(
            screen.getByRole('combobox', { name: tMock('chatGraphRoutingPathMode') }),
        ).toHaveTextContent(tMock('chatGraphRoutingPathModeNeighbors'));
        expect(
            screen.getByRole('combobox', { name: tMock('raptorClusteringAlgorithm') }),
        ).toHaveTextContent(tMock('raptorClusteringAlgorithmKMeans'));
    });
});

describe('AdminAgentTab — submit', () => {
    it('submits the form from the save button', async () => {
        // Rendered with the component's OWN default open state (only the
        // "general" section), which is what a first-time visitor sees.
        // See the constraint-validation test below for why that matters.
        localStorage.removeItem(STORAGE_KEY);
        const onSubmit = vi.fn((e: React.FormEvent) => e.preventDefault());
        render(
            <AdminAgentTab siteConfigs={{}} setSiteConfigs={vi.fn()} onSubmit={onSubmit} />,
        );

        await userEvent.click(screen.getByRole('button', { name: new RegExp(tMock('saveSettings'), 'i') }));
        expect(onSubmit).toHaveBeenCalledTimes(1);
    });

    it('submits with every section expanded — the form passes constraint validation', async () => {
        // ORACLE: the HTML constraint-validation algorithm, run by jsdom, not by
        // this component. This is the direct inverse of the bug card KI-710
        // fixed and replaces the test that pinned it: hnsw_ef_search carried
        // min="1" step="10" with a default of 150, so `min + n*step` never
        // produced 150, the field was permanently invalid, and jsdom (like the
        // browser) refuses to fire `submit` for an invalid form — clicking Save
        // did nothing at all whenever the "Hybrid Search" section was expanded.
        //
        // beforeEach seeds localStorage with every section open, which is what
        // makes this the whole-form assertion: all 72 number fields are in the
        // <form> and one invalid field is enough to block submission.
        const onSubmit = vi.fn((e: React.FormEvent) => e.preventDefault());
        const { container } = render(
            <AdminAgentTab siteConfigs={{}} setSiteConfigs={vi.fn()} onSubmit={onSubmit} />,
        );

        const form = container.querySelector('form')!;
        const invalid = Array.from(container.querySelectorAll('input'))
            .filter(i => !i.checkValidity())
            .map(i => container.querySelector(`label[for="${CSS.escape(i.id)}"]`)?.textContent?.trim());

        expect(invalid).toEqual([]);
        expect(form.checkValidity()).toBe(true);

        await userEvent.click(screen.getByRole('button', { name: new RegExp(tMock('saveSettings'), 'i') }));
        expect(onSubmit).toHaveBeenCalledTimes(1);
    });

    it('gives every numeric row a default value that satisfies its own min/max/step', () => {
        // ORACLE: the HTML constraint-validation algorithm again — but applied
        // per field, off the attributes React actually rendered, so it does not
        // depend on any table maintained by hand. Each field is checked on a
        // detached CLONE with `disabled` stripped, because a disabled control is
        // barred from constraint validation (`willValidate === false`) and would
        // report itself valid: that is exactly what hid two of the three defects
        // card KI-710 found (chat_graph_routing_ppr_damping is disabled until
        // path mode is "ppr", raptor_leiden_resolution until the clustering
        // algorithm is "leiden"), each of which blocked Save for the whole form
        // the moment an operator turned its gate on.
        //
        // cloneNode(true) carries the value because React renders a controlled
        // input's value as an ATTRIBUTE as well as a property (verified in
        // jsdom 29 while writing this test) — the non-empty count below is the
        // guard against that silently ceasing to be true and making every
        // assertion vacuous.
        const { container } = renderTab();

        const numbers = Array.from(container.querySelectorAll<HTMLInputElement>('input[type="number"]'));
        expect(numbers).toHaveLength(102); // same census as the control-census test above

        const withDefault = numbers.filter(i => i.getAttribute('value') !== '');
        // 80 of the 92 rows ship a default (60 before the upstream merge, -2
        // removed tabular_semantic_* rows, +22 new rows that all carry one in
        // upstream's source); the other 12 default to '' (the four
        // rerank_blend_alpha_* overrides, the three top_n_* overrides, the four
        // query_cache_similarity_threshold* rows and query_cache_ttl_hours),
        // and an empty value is exempt from range/step validation by the spec.
        // +3 chat-attachment rows, all with a default: 83; +1 max file size (MB): 84.
        // +5 publication thresholds, all with a default: 89.
        // +1 token limit of the inlined rules (agent mode), with a default: 90.
        expect(withDefault).toHaveLength(90);

        const offenders = withDefault
            .filter(input => {
                const clone = input.cloneNode(true) as HTMLInputElement;
                clone.removeAttribute('disabled');
                return !clone.checkValidity();
            })
            .map(input => {
                const label = container.querySelector(`label[for="${CSS.escape(input.id)}"]`);
                return `${label?.textContent?.trim()}: value=${input.getAttribute('value')} min=${input.getAttribute('min')} step=${input.getAttribute('step')}`;
            });

        expect(offenders).toEqual([]);
    });

    it('detects a step mismatch at all (positive control for the check above)', () => {
        // ORACLE: the same algorithm, run against a SYNTHETIC input carrying the
        // exact attributes hnsw_ef_search used to carry. Without this, the check
        // above could pass because the mechanism never fires. It also records the
        // defect shape now that the bug test that documented it is gone.
        // `defaultValue`, not `value`+`readOnly`: a readonly control is barred
        // from constraint validation just like a disabled one, which would make
        // this control report itself valid and prove nothing.
        const { container } = render(
            // eslint-disable-next-line design-system/no-raw-ui-elements -- the subject IS the native constraint-validation algorithm; a DS Input would only add a wrapper between this fixture and the attributes under test
            <input type="number" min="1" max="1000" step="10" defaultValue="150" />,
        );
        const historic = container.querySelector('input')!;
        expect(historic.checkValidity()).toBe(false);
        expect(historic.validity.stepMismatch).toBe(true);
    });

    it('stays submittable when the two gated float rows are switched on', () => {
        // ORACLE: the HTML constraint-validation algorithm, on the two rows that
        // are disabled at defaults. An operator who picks path mode "ppr" or the
        // "leiden" clustering algorithm enables them, which un-bars them from
        // validation — before card KI-710 that turned Save into a no-op for the
        // whole tab. The two site_config values come from the backend
        // (chat/siteconfig.go: chat_graph_routing_path_mode, and
        // raptor_clustering_algorithm), not from this component.
        const { container } = renderTab({
            chat_graph_routing_path_mode: 'ppr',
            raptor_clustering_algorithm: 'leiden',
        });

        expect(fieldByLabel(tMock('chatGraphRoutingPPRDamping'))).toBeEnabled();
        expect(fieldByLabel(tMock('raptorLeidenResolution'))).toBeEnabled();

        const invalid = Array.from(container.querySelectorAll('input'))
            .filter(i => !i.checkValidity())
            .map(i => container.querySelector(`label[for="${CSS.escape(i.id)}"]`)?.textContent?.trim());

        expect(invalid).toEqual([]);
        expect(container.querySelector('form')!.checkValidity()).toBe(true);
    });

    it('does not submit the form when a checkbox is toggled', async () => {
        // ORACLE: HTML form semantics. The DS Checkbox and SelectTrigger are
        // <button> elements inside the <form>; a button that defaulted to
        // type="submit" would save the settings on every click. Radix sets
        // type="button", and this is the check that it does.
        const onSubmit = vi.fn((e: React.FormEvent) => e.preventDefault());
        function Harness() {
            const [siteConfigs, setSiteConfigs] = useState<Record<string, string>>({});
            return (
                <AdminAgentTab
                    siteConfigs={siteConfigs}
                    setSiteConfigs={setSiteConfigs}
                    onSubmit={onSubmit}
                />
            );
        }
        const { container } = render(<Harness />);

        await userEvent.click(screen.getByRole('checkbox', { name: tMock('cragEnabled') }));
        await userEvent.click(within(container).getAllByRole('button', { expanded: true })[0]);

        expect(onSubmit).not.toHaveBeenCalled();
    });
});
