import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureBasis, ArchitectureCardSchema, ArchitectureCorrectionKind, ArchitectureHitSchema, ArchitectureItemKind, ArchitectureItemSchema, ArchitectureLinkKind,
  ArchitectureStatus, GetArchitectureConnectionResponseSchema, type ArchitectureItem,
} from '@lgtm/api/architecture';
import { h, render, type ComponentChild } from 'preact';
import { BoardShell, ConnectionPanel, FilterMenu, ItemPanel, SearchBox, type ConnectionPanelProps, type ItemPanelProps, type SearchBoxProps } from '../src/screens/architecture/board';

const settle = () => new Promise((done) => setTimeout(done, 40));
const file = (name: string, more: object = {}) => ({ id: 'f:' + name, kind: ArchitectureItemKind.FILE, label: name, path: 'src/server/' + name, ...more });

function item(change: object = {}): ArchitectureItem {
  return create(ArchitectureItemSchema, {
    card: { id: 'f:store.go', kind: ArchitectureItemKind.FILE, label: 'store.go', summary: 'Reads and writes the saved graph.', path: 'src/server/store.go', files: 1, lines: 240, language: 'Go', process: 'server', entryPoint: true },
    details: 'It keeps one row for each graph.\n\nA refresh writes a new row and keeps the old one.',
    breadcrumbs: [{ id: 'sys', label: 'Studio' }, { id: 'a:server', label: 'Server' }, { id: 'f:store.go', label: 'store.go' }],
    evidence: [{ path: 'src/server/store.go', line: 12, endLine: 40, revision: '0123456789abcdef', note: 'The table is created here.' }],
    uses: [
      { card: { id: 't:graphs', kind: ArchitectureItemKind.STORE, label: 'graphs', detailKind: 'table' }, basis: ArchitectureBasis.OBSERVED, parts: [{ kind: ArchitectureLinkKind.STORE_WRITE, observed: 3 }] },
      { card: { id: 'x:clock', kind: ArchitectureItemKind.EXTERNAL, label: 'clock' }, basis: ArchitectureBasis.INFERRED, crossesProcess: true, parts: [{ kind: ArchitectureLinkKind.EXTERNAL, inferred: 1 }] },
    ],
    usesTotal: 40,
    usedBy: Array.from({ length: 8 }, (_, i) => ({ card: file('user' + i + '.go'), basis: ArchitectureBasis.OBSERVED, parts: [{ kind: ArchitectureLinkKind.CALL, observed: i + 1 }] })),
    usedByTotal: 8,
    endpoints: [{ id: 'e:save', kind: ArchitectureItemKind.ENDPOINT, label: 'Save a graph', method: 'POST', address: '/graphs', path: 'src/server/store.go', line: 88 }],
    symbols: [{ id: 's:Save', kind: ArchitectureItemKind.SYMBOL, label: 'Save', detailKind: 'function', line: 90 }],
    findings: [{ id: 'n1', kind: 'large_file', severity: 2, title: 'A large file', detail: 'Split the reads from the writes.', evidence: [{ path: 'src/server/store.go', line: 0 }] }],
    corrections: [
      { id: 'c1', kind: ArchitectureCorrectionKind.NOTE, itemId: 'f:store.go', text: 'Ask before changing the schema.', applied: true },
      { id: 'c2', kind: ArchitectureCorrectionKind.HIDE_LINK, itemId: 'f:store.go', toItemId: 'f:gone.go', applied: false },
    ],
    notes: ['Ask before changing the schema.'],
    openPath: 'src/server/store.go', openLine: 1,
    flowIds: ['flow-save'],
    describedBy: 'agent',
    ...change,
  });
}

describe('the panels of the Architecture map', () => {
  let root: HTMLDivElement;
  const draw = (node: ComponentChild) => render(node, root);
  const button = (text: string, within: ParentNode = root) => {
    const found = [...within.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === text || b.getAttribute('aria-label') === text);
    if (!found) throw new Error('No button ' + text);
    return found;
  };
  const section = (title: string) => {
    const found = [...root.querySelectorAll<HTMLElement>('.archb-section')].find((s) => s.querySelector('h3')!.firstChild!.textContent === title);
    if (!found) throw new Error('No section ' + title);
    return found;
  };
  const type = (el: HTMLInputElement | HTMLTextAreaElement, text: string) => { el.value = text; el.dispatchEvent(new Event('input', { bubbles: true })); };
  const choose = (el: HTMLSelectElement, value: number | string) => { el.value = String(value); el.dispatchEvent(new Event('change', { bubbles: true })); };
  const key = (el: Element, k: string) => { const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }); el.dispatchEvent(e); return e; };

  beforeEach(() => { root = document.createElement('div'); document.body.append(root); });
  afterEach(() => { render(null, root); root.remove(); vi.useRealTimers(); });

  describe('the item panel', () => {
    let calls: { [K in 'onNavigate' | 'onOpenSource' | 'onAsk' | 'onTrace' | 'onCorrect' | 'onRemoveCorrection' | 'onClose' | 'onFlow' | 'onTargetQuery']: ReturnType<typeof vi.fn> };
    const panel = (props: Partial<ItemPanelProps> = {}) => draw(h(ItemPanel, { item: item(), loading: false, ...calls, ...props } as ItemPanelProps));
    beforeEach(() => {
      calls = { onNavigate: vi.fn(), onOpenSource: vi.fn(), onAsk: vi.fn(), onTrace: vi.fn(), onCorrect: vi.fn(), onRemoveCorrection: vi.fn(), onClose: vi.fn(), onFlow: vi.fn(), onTargetQuery: vi.fn() };
    });

    it('starts with the plain summary, then says where the item is', () => {
      panel();
      const aside = root.querySelector('aside')!;
      expect(aside.getAttribute('aria-label')).toBe('Details of store.go');
      expect(aside.querySelector('h2')!.textContent).toBe('store.go');
      const body = aside.querySelector('.archb-panel-body')!;
      expect(body.querySelector('.archb-summary')!.textContent).toBe('Reads and writes the saved graph.');
      expect([...body.querySelectorAll('.archb-detail')].map((p) => p.textContent)).toEqual(['It keeps one row for each graph.', 'A refresh writes a new row and keeps the old one.']);
      expect(body.textContent).toContain('Described by the Architecture agent.');
      // The summary comes before every list.
      expect(body.firstElementChild!.querySelector('.archb-summary')).not.toBeNull();
      const where = section('Where it is');
      expect(where.textContent).toContain('src/server/store.go');
      expect(where.textContent).toContain('1 file, 240 lines');
      expect(where.textContent).toContain('Go');
      button('Server', where).click();
      expect(calls.onNavigate).toHaveBeenLastCalledWith('a:server');
      button('src/server/store.go', where).click();
      expect(calls.onOpenSource).toHaveBeenLastCalledWith('src/server/store.go', 1);
    });

    it('lists what the item uses and what uses it, with totals, and each row leads to that item', () => {
      panel();
      const uses = section('Uses');
      expect(uses.querySelector('h3 .count')!.textContent).toBe('40');
      expect(uses.textContent).toContain('Showing 2 of 40');
      const rows = [...uses.querySelectorAll<HTMLButtonElement>('.archb-row')];
      expect(rows.map((r) => r.querySelector('b')!.textContent)).toEqual(['graphs', 'clock']);
      // An observed link says its kinds. An inferred link also says so in words, and names a process boundary.
      expect(rows[0]!.querySelector('small')!.textContent).toBe('Store writes 3');
      expect(rows[1]!.querySelector('small')!.textContent).toBe('External use 1, Inferred, crosses a process boundary');
      rows[1]!.click();
      expect(calls.onNavigate).toHaveBeenLastCalledWith('x:clock');
    });

    it('collapses a long list until a person asks for all of it', async () => {
      panel();
      const usedBy = section('Used by');
      expect(usedBy.querySelectorAll('.archb-row')).toHaveLength(6);
      const more = button('Show all 8', usedBy);
      expect(more.getAttribute('aria-expanded')).toBe('false');
      more.click();
      await settle();
      expect(usedBy.querySelectorAll('.archb-row')).toHaveLength(8);
      button('Show fewer', usedBy).click();
      await settle();
      expect(usedBy.querySelectorAll('.archb-row')).toHaveLength(6);
    });

    it('opens the source from an evidence row, and shows endpoints, definitions, findings, flows and notes', () => {
      panel({ flows: [{ id: 'flow-save', title: 'Saving a graph' }] });
      const evidence = section('Evidence').querySelector<HTMLButtonElement>('.archb-evidence')!;
      expect(evidence.getAttribute('aria-label')).toBe('Open src/server/store.go:12-40');
      expect(evidence.textContent).toContain('The table is created here.');
      expect(evidence.querySelector('.tag')!.textContent).toBe('01234567');
      evidence.click();
      expect(calls.onOpenSource).toHaveBeenLastCalledWith('src/server/store.go', 12);
      const endpoint = section('Endpoints').querySelector<HTMLButtonElement>('.archb-row')!;
      expect(endpoint.querySelector('b')!.textContent).toBe('POST /graphs');
      endpoint.click();
      expect(calls.onNavigate).toHaveBeenLastCalledWith('e:save');
      expect(section('Definitions').querySelector('.archb-row small')!.textContent).toBe('function, line 90');
      const finding = section('Findings').querySelector('.archb-finding')!;
      expect(finding.getAttribute('data-severity')).toBe('warning');
      expect(finding.querySelector('h4')!.textContent).toBe('WarningA large file');
      finding.querySelector<HTMLButtonElement>('.archb-evidence')!.click();
      expect(calls.onOpenSource).toHaveBeenLastCalledWith('src/server/store.go', 0);
      button('Saving a graph', section('Flows')).click();
      expect(calls.onFlow).toHaveBeenLastCalledWith('flow-save');
      expect(section('Notes').textContent).toContain('Ask before changing the schema.');
    });

    it('asks about the item, and traces a path to a target that the person picks', async () => {
      panel({ targets: [create(ArchitectureCardSchema, file('api.go')), create(ArchitectureCardSchema, file('jobs.go')), create(ArchitectureCardSchema, file('store.go'))] });
      button('Ask about this').click();
      expect(calls.onAsk).toHaveBeenLastCalledWith('f:store.go');
      button('Trace a path').click();
      await settle();
      const field = root.querySelector<HTMLInputElement>('.archb-target input')!;
      expect(root.querySelector('.archb-target label')!.textContent).toBe('Trace a path from store.go to');
      field.focus();
      type(field, 'jobs');
      await settle();
      expect(calls.onTargetQuery).toHaveBeenLastCalledWith('jobs');
      const options = [...root.querySelectorAll('.archb-target [role="option"]')];
      // The item itself is never offered as its own target.
      expect(options.map((o) => o.querySelector('b')!.textContent)).toEqual(['jobs.go']);
      key(field, 'ArrowDown');
      await settle();
      expect(field.getAttribute('aria-activedescendant')).toBe(options[0]!.id);
      key(field, 'Enter');
      expect(calls.onTrace).toHaveBeenLastCalledWith('f:store.go', 'f:jobs.go');
    });

    it('saves each kind of correction from its form', async () => {
      const targets = [create(ArchitectureCardSchema, { id: 'a:data', kind: ArchitectureItemKind.AREA, label: 'Data' }), create(ArchitectureCardSchema, file('api.go'))];
      panel({ targets });
      button('Correct this').click();
      await settle();
      const form = () => root.querySelector<HTMLFormElement>('form.archb-form')!;
      const submit = async () => { form().dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); await settle(); };
      const kind = async (k: ArchitectureCorrectionKind) => { choose(form().querySelector<HTMLSelectElement>('select')!, k); await settle(); };
      expect(form().getAttribute('aria-label')).toBe('Correct store.go');
      // Rename starts from the present name.
      const name = form().querySelector<HTMLInputElement>('input[type="text"]')!;
      expect(name.value).toBe('store.go');
      type(name, '  Graph store ');
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.RENAME, itemId: 'f:store.go', text: 'Graph store' });

      await kind(ArchitectureCorrectionKind.DESCRIBE);
      expect(form().querySelector('textarea')!.value).toBe('Reads and writes the saved graph.');
      type(form().querySelector('textarea')!, 'Keeps every saved graph.');
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.DESCRIBE, itemId: 'f:store.go', text: 'Keeps every saved graph.' });

      await kind(ArchitectureCorrectionKind.NOTE);
      expect(button('Save', form()).disabled).toBe(true);
      type(form().querySelector('textarea')!, 'é'.repeat(1001));
      await settle();
      expect(form().querySelector('[role="alert"]')!.textContent).toBe('The text is longer than 2,000 bytes.');
      expect(button('Save', form()).disabled).toBe(true);
      type(form().querySelector('textarea')!, 'Owned by the data team.');
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.NOTE, itemId: 'f:store.go', text: 'Owned by the data team.' });

      await kind(ArchitectureCorrectionKind.STATUS);
      choose(form().querySelectorAll<HTMLSelectElement>('select')[1]!, ArchitectureStatus.LEGACY);
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.STATUS, itemId: 'f:store.go', status: ArchitectureStatus.LEGACY });

      await kind(ArchitectureCorrectionKind.MOVE);
      expect(button('Save', form()).disabled).toBe(true);
      const area = form().querySelector<HTMLInputElement>('.archb-target input')!;
      area.focus(); await settle();
      // Only an area can take the item.
      expect([...form().querySelectorAll('[role="option"] b')].map((b) => b.textContent)).toEqual(['Data']);
      form().querySelector<HTMLElement>('[role="option"]')!.click();
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.MOVE, itemId: 'f:store.go', toItemId: 'a:data' });

      await kind(ArchitectureCorrectionKind.ADD_LINK);
      const other = form().querySelector<HTMLInputElement>('.archb-target input')!;
      other.focus(); type(other, 'api'); await settle();
      key(other, 'Enter'); await settle();
      choose(form().querySelectorAll<HTMLSelectElement>('select')[1]!, ArchitectureLinkKind.HTTP);
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.ADD_LINK, itemId: 'f:store.go', toItemId: 'f:api.go', linkKind: ArchitectureLinkKind.HTTP });
      expect(form().textContent).toContain('draws it as inferred');

      await kind(ArchitectureCorrectionKind.HIDE_LINK);
      const arrows = form().querySelectorAll<HTMLSelectElement>('select')[1]!;
      expect([...arrows.options].map((o) => o.textContent).slice(0, 3)).toEqual(['store.go → graphs', 'store.go → clock', 'user0.go → store.go']);
      choose(arrows, 'f:user0.go\nf:store.go');
      await settle(); await submit();
      expect(calls.onCorrect).toHaveBeenLastCalledWith({ kind: ArchitectureCorrectionKind.HIDE_LINK, itemId: 'f:user0.go', toItemId: 'f:store.go' });
      expect(calls.onCorrect).toHaveBeenCalledTimes(7);
    });

    it('lists the saved corrections, says when one is not applied, and removes one', () => {
      panel();
      const rows = [...section('Corrections').querySelectorAll('.archb-correction')];
      expect(rows.map((r) => r.querySelector('b')!.textContent)).toEqual(['Add a note', 'Hide a link']);
      expect(rows[0]!.textContent).toContain('Ask before changing the schema.');
      expect(rows[1]!.textContent).toContain('store.go → f:gone.go');
      expect(rows[1]!.textContent).toContain('Not applied: the newest map no longer holds this item.');
      button('Remove the correction: Add a note, Ask before changing the schema.').click();
      expect(calls.onRemoveCorrection).toHaveBeenLastCalledWith('c1');
    });

    it('disables the forms while a correction is saved, and shows why one was refused', async () => {
      panel();
      button('Correct this').click();
      await settle();
      panel({ saving: true, error: 'The server refused the correction.' });
      await settle();
      expect(button('Saving…').disabled).toBe(true);
      expect(root.querySelector<HTMLSelectElement>('form select')!.disabled).toBe(true);
      expect([...root.querySelectorAll('[role="alert"]')].map((a) => a.textContent)).toEqual(['The server refused the correction.']);
      expect(root.querySelector<HTMLButtonElement>('.archb-correction button')!.disabled).toBe(true);
    });

    it('shows a loading state and an empty state, and closes', () => {
      panel({ item: null, loading: true });
      expect(root.querySelector('aside')!.getAttribute('aria-busy')).toBe('true');
      expect(root.querySelector('[role="status"]')!.textContent).toBe('Loading the details…');
      panel({ item: null, loading: false });
      expect(root.querySelector('.archb-panel-state')!.textContent).toBe('No item selected');
      button('Close details').click();
      expect(calls.onClose).toHaveBeenCalledTimes(1);
    });
  });

  describe('the connection panel', () => {
    let calls: { [K in 'onOpenSource' | 'onNavigate' | 'onHide' | 'onPage' | 'onClose']: ReturnType<typeof vi.fn> };
    const response = (total = 2) => create(GetArchitectureConnectionResponseSchema, {
      from: { id: 'd:api', kind: ArchitectureItemKind.FOLDER, label: 'API' }, to: { id: 'd:jobs', kind: ArchitectureItemKind.FOLDER, label: 'Jobs' }, total,
      connections: [
        { from: { id: 's:Start', kind: ArchitectureItemKind.SYMBOL, label: 'Start' }, to: { id: 's:Run', kind: ArchitectureItemKind.SYMBOL, label: 'Run' }, kind: ArchitectureLinkKind.CALL, basis: ArchitectureBasis.OBSERVED, label: 'jobs.Run',
          evidence: [{ path: 'src/server/api/start.go', line: 31, revision: 'abcdef0123', note: 'The call.' }] },
        { from: file('api.go'), to: file('queue.go'), kind: ArchitectureLinkKind.QUEUE, basis: ArchitectureBasis.INFERRED, statedBy: 'agent', reason: 'Both name the queue analysis.', crossesProcess: true },
      ],
    });
    const panel = (props: Partial<ConnectionPanelProps> = {}) => draw(h(ConnectionPanel, { connection: response(), loading: false, ...calls, ...props } as ConnectionPanelProps));
    beforeEach(() => { calls = { onOpenSource: vi.fn(), onNavigate: vi.fn(), onHide: vi.fn(), onPage: vi.fn(), onClose: vi.fn() }; });

    it('names the two ends, counts the connections, and tells observed from inferred in words', () => {
      panel();
      expect(root.querySelector('aside')!.getAttribute('aria-label')).toBe('Link API → Jobs');
      expect(root.querySelector('.archb-panel-lead .archb-summary')!.textContent).toBe('2 connections, 1 observed, 1 inferred');
      expect(root.querySelector('.archb-panel-lead')!.textContent).toContain('This link crosses a process boundary.');
      const [seen, stated] = [...root.querySelectorAll<HTMLElement>('.archb-one')];
      expect(seen!.dataset.basis).toBe('observed');
      expect(seen!.querySelector('.archb-basis')!.textContent).toBe('Observed in the source.');
      expect(seen!.querySelector('.archb-one-kind')!.textContent).toBe('Callsjobs.Run');
      expect(stated!.dataset.basis).toBe('inferred');
      expect(stated!.querySelector('.archb-basis')!.textContent).toBe('Inferred. The Architecture agent stated it, and the scan did not find it. Reason: Both name the queue analysis.');
      expect(stated!.querySelector('.archb-one-kind')!.textContent).toBe('QueueOther process');
      expect(stated!.querySelector('.archb-evidence')).toBeNull();
    });

    it('opens the source of a connection, leads to its ends, and hides the arrow', () => {
      panel();
      const evidence = root.querySelector<HTMLButtonElement>('.archb-one .archb-evidence')!;
      expect(evidence.getAttribute('aria-label')).toBe('Open src/server/api/start.go:31');
      evidence.click();
      expect(calls.onOpenSource).toHaveBeenLastCalledWith('src/server/api/start.go', 31);
      button('Run', root.querySelector('.archb-one')!).click();
      expect(calls.onNavigate).toHaveBeenLastCalledWith('s:Run');
      button('API', root.querySelector('.archb-panel-lead')!).click();
      expect(calls.onNavigate).toHaveBeenLastCalledWith('d:api');
      button('Hide this link').click();
      expect(calls.onHide).toHaveBeenLastCalledWith('d:api', 'd:jobs');
      button('Close link').click();
      expect(calls.onClose).toHaveBeenCalledTimes(1);
    });

    it('pages a long list of connections', () => {
      panel({ connection: response(120), page: 1, pageSize: 50 });
      const pager = root.querySelector('.archb-panel-pager')!;
      expect(pager.querySelector('.num')!.textContent).toBe('51 to 52 of 120');
      expect(root.querySelector('ol.archb-connections')!.getAttribute('start')).toBe('51');
      button('Next', pager).click();
      expect(calls.onPage).toHaveBeenLastCalledWith(2);
      button('Previous', pager).click();
      expect(calls.onPage).toHaveBeenLastCalledWith(0);
      panel();
      expect(root.querySelector('.archb-panel-pager')).toBeNull();
    });

    it('shows a loading state', () => {
      panel({ connection: null, loading: true });
      expect(root.querySelector('[role="status"]')!.textContent).toBe('Loading the connections…');
    });
  });

  describe('the search box', () => {
    let calls: { onQuery: ReturnType<typeof vi.fn>; onPick: ReturnType<typeof vi.fn> };
    const hits = [
      create(ArchitectureHitSchema, { card: file('store.go'), boardId: 'a:server', breadcrumbs: [{ id: 'sys', label: 'Studio' }, { id: 'a:server', label: 'Server' }, { id: 'f:store.go', label: 'store.go' }] }),
      create(ArchitectureHitSchema, { card: { id: 's:Save', kind: ArchitectureItemKind.SYMBOL, label: 'Save', detailKind: 'function' }, boardId: 'f:store.go', breadcrumbs: [{ id: 'sys', label: 'Studio' }] }),
    ];
    const box = (props: Partial<SearchBoxProps> = {}) => draw(h(SearchBox, { hits: [], busy: false, delay: 0, ...calls, ...props } as SearchBoxProps));
    const input = () => root.querySelector<HTMLInputElement>('.archb-search input')!;
    beforeEach(() => { calls = { onQuery: vi.fn(), onPick: vi.fn() }; });

    it('reports what a person types after a short silence, and an empty text at once', () => {
      vi.useFakeTimers();
      box({ delay: 150 });
      input().focus();
      type(input(), 'sto'); type(input(), 'stor');
      expect(calls.onQuery).not.toHaveBeenCalled();
      vi.advanceTimersByTime(150);
      expect(calls.onQuery.mock.calls).toEqual([['stor']]);
      type(input(), 'store'); type(input(), '');
      expect(calls.onQuery.mock.calls).toEqual([['stor'], ['']]);
      vi.advanceTimersByTime(500);
      expect(calls.onQuery).toHaveBeenCalledTimes(2);
    });

    it('moves through the hits with the arrow keys and picks with Enter', async () => {
      box();
      input().focus(); type(input(), 'st');
      box({ hits, total: 9 });
      await settle();
      expect(input().getAttribute('role')).toBe('combobox');
      expect(input().getAttribute('aria-expanded')).toBe('true');
      const options = [...root.querySelectorAll<HTMLElement>('[role="option"]')];
      expect(options.map((o) => o.querySelector('b')!.textContent)).toEqual(['store.go', 'Save']);
      expect(options[0]!.querySelector('small')!.textContent).toBe('FileStudio / Server');
      expect(root.querySelector('.archb-search-foot')!.textContent).toBe('Showing 2 of 9');
      key(input(), 'ArrowDown'); await settle();
      key(input(), 'ArrowDown'); await settle();
      expect(input().getAttribute('aria-activedescendant')).toBe(options[1]!.id);
      expect(options[1]!.getAttribute('aria-selected')).toBe('true');
      key(input(), 'ArrowDown'); await settle();
      expect(input().getAttribute('aria-activedescendant')).toBe(options[0]!.id);
      key(input(), 'ArrowUp'); await settle();
      expect(input().getAttribute('aria-activedescendant')).toBe(options[1]!.id);
      expect(key(input(), 'Enter').defaultPrevented).toBe(true);
      expect(calls.onPick).toHaveBeenLastCalledWith(hits[1]);
      await settle();
      expect(root.querySelector('[role="listbox"]')).toBeNull();
    });

    it('picks a hit on a click, and says when nothing matched', async () => {
      box({ hits });
      input().focus(); type(input(), 'st');
      await settle();
      root.querySelector<HTMLElement>('[role="option"]')!.click();
      expect(calls.onPick).toHaveBeenLastCalledWith(hits[0]);
      box({ hits: [] });
      input().focus(); type(input(), 'zzz');
      await settle();
      expect(root.querySelector('.archb-search-foot')!.textContent).toBe('No results');
      box({ hits: [], busy: true });
      await settle();
      expect(root.querySelector('.archb-search-foot')!.textContent).toBe('Searching…');
    });

    it('clears with Escape, and takes the focus on the slash key from outside a text field', async () => {
      box({ hits });
      const other = document.createElement('textarea');
      document.body.append(other);
      other.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true }));
      expect(document.activeElement).not.toBe(input());
      const slash = new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true });
      document.body.dispatchEvent(slash);
      expect(slash.defaultPrevented).toBe(true);
      expect(document.activeElement).toBe(input());
      type(input(), 'st');
      await settle();
      expect(key(input(), 'Escape').defaultPrevented).toBe(true);
      await settle();
      expect(input().value).toBe('');
      expect(calls.onQuery).toHaveBeenLastCalledWith('');
      expect(root.querySelector('[role="listbox"]')).toBeNull();
      other.remove();
      box({ hits, hotkey: false });
      await settle();
      input().blur();
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true, cancelable: true }));
      expect(document.activeElement).not.toBe(input());
    });
  });

  describe('the filter menu', () => {
    it('hides and shows kinds of link and statuses', async () => {
      const onHiddenKinds = vi.fn(), onHiddenStatuses = vi.fn();
      const menu = (kinds: ArchitectureLinkKind[], statuses: ArchitectureStatus[]) => draw(h(FilterMenu, { hiddenKinds: kinds, hiddenStatuses: statuses, onHiddenKinds, onHiddenStatuses }));
      menu([], [ArchitectureStatus.TEST]);
      const open = root.querySelector<HTMLButtonElement>('.archb-filter > button')!;
      expect(open.getAttribute('aria-expanded')).toBe('false');
      expect(open.querySelector('.count')!.getAttribute('aria-label')).toBe('1 hidden');
      open.click();
      await settle();
      expect(open.getAttribute('aria-expanded')).toBe('true');
      const box = (name: string) => [...root.querySelectorAll('label')].find((l) => l.textContent === name)!.querySelector('input')!;
      expect([...root.querySelectorAll('legend')].map((l) => l.textContent)).toEqual(['Kinds of link', 'Cards by status']);
      expect(root.querySelectorAll('.archb-filter-pop input')).toHaveLength(18);
      expect(box('Imports').checked).toBe(true);
      expect(box('Test').checked).toBe(false);
      box('Imports').click();
      expect(onHiddenKinds).toHaveBeenLastCalledWith([ArchitectureLinkKind.IMPORT]);
      box('Test').click();
      expect(onHiddenStatuses).toHaveBeenLastCalledWith([]);
      menu([ArchitectureLinkKind.IMPORT], [ArchitectureStatus.TEST]);
      await settle();
      box('Generated').click();
      expect(onHiddenStatuses).toHaveBeenLastCalledWith([ArchitectureStatus.TEST, ArchitectureStatus.GENERATED]);
      [...root.querySelectorAll<HTMLButtonElement>('.archb-filter-pop button')].find((b) => b.textContent === 'Show everything')!.click();
      expect(onHiddenKinds).toHaveBeenLastCalledWith([]);
      expect(onHiddenStatuses).toHaveBeenLastCalledWith([]);
      // Escape closes the menu and gives the focus back to its button.
      const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
      box('Imports').dispatchEvent(escape);
      await settle();
      expect(escape.defaultPrevented).toBe(true);
      expect(root.querySelector('.archb-filter-pop')).toBeNull();
      expect(document.activeElement).toBe(open);
    });
  });

  it('places a panel beside the board', () => {
    draw(h(BoardShell, { panel: h('aside', { id: 'the-panel' }) }, h('section', { id: 'the-board' })));
    expect(root.querySelector('.archb-shell')!.getAttribute('data-panel')).toBe('true');
    expect(root.querySelector('.archb-shell-board #the-board')).not.toBeNull();
    expect(root.querySelector('.archb-shell-panel #the-panel')).not.toBeNull();
    draw(h(BoardShell, { panel: null }, h('section', { id: 'the-board' })));
    expect(root.querySelector('.archb-shell-panel')).toBeNull();
  });

  it('starts the sheet of a phone low, and makes it tall with its handle', async () => {
    draw(h(BoardShell, { panel: h('aside', { id: 'the-panel' }) }, h('section', { id: 'the-board' })));
    const shell = root.querySelector('.archb-shell')!, handle = root.querySelector<HTMLButtonElement>('.archb-shell-handle')!;
    expect(shell.getAttribute('data-sheet')).toBe('low');
    expect(handle.getAttribute('aria-expanded')).toBe('false');
    expect(handle.getAttribute('aria-label')).toBe('Show more of the details');
    handle.click();
    await settle();
    expect(shell.getAttribute('data-sheet')).toBe('tall');
    expect(handle.getAttribute('aria-expanded')).toBe('true');
    expect(handle.getAttribute('aria-label')).toBe('Show less of the details');
  });
});
