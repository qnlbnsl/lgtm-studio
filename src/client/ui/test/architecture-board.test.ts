import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { ArchitectureAreaKind, ArchitectureBasis, ArchitectureBoardSchema, ArchitectureItemKind, ArchitectureLinkKind, ArchitectureStatus, type ArchitectureBoard } from '@lgtm/api/architecture';
import { h, render } from 'preact';
import { BoardView, linkKey, type BoardMark, type BoardViewProps } from '../src/screens/architecture/board';
import { openingZoom, wholeZoom } from '../src/screens/architecture/board/canvas';

/** A board of three areas in a row, one user outside and one store outside. */
function sample(change: Partial<Parameters<typeof create<typeof ArchitectureBoardSchema>>[1] & object> = {}): ArchitectureBoard {
  return create(ArchitectureBoardSchema, {
    graphId: 'g1',
    focus: { id: 'a:server', kind: ArchitectureItemKind.AREA, label: 'Server', areaKind: ArchitectureAreaKind.SERVICE, process: 'server' },
    breadcrumbs: [{ id: 'sys', label: 'Studio', kind: ArchitectureItemKind.SYSTEM }, { id: 'a:server', label: 'Server', kind: ArchitectureItemKind.AREA }],
    cards: [
      { id: 'd:api', kind: ArchitectureItemKind.FOLDER, label: 'API', summary: 'Answers the calls of the website.', files: 42, children: 3, entryPoint: true, process: 'server' },
      { id: 'd:jobs', kind: ArchitectureItemKind.FOLDER, label: 'Jobs', summary: 'Runs the analysis jobs.', files: 7, children: 2, status: ArchitectureStatus.LEGACY, findings: 2, changed: 1, process: 'server' },
      { id: 'f:store.go', kind: ArchitectureItemKind.FILE, label: 'store.go', summary: 'Reads and writes the graph.', path: 'src/server/store.go', files: 1, language: 'Go', corrected: true, process: 'server' },
    ],
    usedBy: [{ id: 'a:website', kind: ArchitectureItemKind.AREA, label: 'Website', areaKind: ArchitectureAreaKind.INTERFACE, children: 4, process: 'website' }],
    uses: [{ id: 't:graphs', kind: ArchitectureItemKind.STORE, label: 'graphs', detailKind: 'table' }],
    links: [
      { from: 'a:website', to: 'd:api', basis: ArchitectureBasis.OBSERVED, connections: 12, crossesProcess: true, label: 'GetArchitectureBoard', parts: [{ kind: ArchitectureLinkKind.RPC, observed: 12 }] },
      { from: 'd:api', to: 'd:jobs', basis: ArchitectureBasis.INFERRED, connections: 1, parts: [{ kind: ArchitectureLinkKind.CALL, inferred: 1 }] },
      { from: 'd:jobs', to: 'f:store.go', basis: ArchitectureBasis.MIXED, connections: 3, parts: [{ kind: ArchitectureLinkKind.CALL, observed: 2, inferred: 1 }] },
      { from: 'f:store.go', to: 't:graphs', basis: ArchitectureBasis.OBSERVED, connections: 5, parts: [{ kind: ArchitectureLinkKind.STORE_WRITE, observed: 3 }, { kind: ArchitectureLinkKind.STORE_READ, observed: 2 }] },
    ],
    pages: 1,
    ...change,
  });
}

const settle = () => new Promise((done) => setTimeout(done, 40));

describe('the board view of the Architecture map', () => {
  let root: HTMLDivElement;
  let calls: { [K in 'onSelect' | 'onOpen' | 'onUp' | 'onLink' | 'onPage' | 'onCrumb']: ReturnType<typeof vi.fn> };

  function draw(props: Partial<BoardViewProps> = {}) {
    render(h(BoardView, { board: sample(), selected: null, ...calls, ...props } as BoardViewProps), root);
  }
  const card = (id: string) => root.querySelector<HTMLElement>(`.archb-card[data-id="${id}"]`)!;
  const main = (id: string) => card(id).querySelector<HTMLButtonElement>('.archb-card-main')!;
  const key = (el: Element, k: string) => { const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }); el.dispatchEvent(e); return e; };
  const linkButton = (from: string, to: string) => [...root.querySelectorAll<HTMLButtonElement>('.archb-linklist button')].find((b) => b.getAttribute('aria-label')!.startsWith(`Link from ${from} to ${to}`))!;

  beforeEach(() => {
    root = document.createElement('div');
    document.body.append(root);
    calls = { onSelect: vi.fn(), onOpen: vi.fn(), onUp: vi.fn(), onLink: vi.fn(), onPage: vi.fn(), onCrumb: vi.fn() };
  });
  afterEach(() => { render(null, root); root.remove(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

  it('draws every card with a name that a screen reader can say', () => {
    draw();
    expect(root.querySelectorAll('.archb-card')).toHaveLength(5);
    expect(main('d:api').getAttribute('aria-label')).toBe('Card, Folder, API, 42 files, uses 1, used by 1, 3 cards inside, entry point, process server');
    expect(main('d:jobs').getAttribute('aria-label')).toBe('Card, Folder, Jobs, 7 files, uses 1, used by 1, 2 cards inside, Legacy, 1 changed file, 2 findings, process server');
    expect(main('f:store.go').getAttribute('aria-label')).toContain('corrected by you');
    expect(main('t:graphs').getAttribute('aria-label')).toBe('Card, Store: table, graphs, uses 0, used by 1');
    expect(card('d:jobs').textContent).toContain('Legacy');
    expect(card('d:api').textContent).toContain('Entry');
    expect(card('a:website').dataset.group).toBe('usedBy');
    expect(card('t:graphs').dataset.group).toBe('uses');
    expect(root.querySelector('[role="group"][aria-label="Inside Server"]')!.querySelectorAll('.archb-card')).toHaveLength(3);
    expect(root.querySelector('section.archb')!.getAttribute('aria-label')).toBe('Map of Server');
  });

  it('places the cards as the layout says, with the users on the left', () => {
    draw();
    const left = (id: string) => parseFloat(card(id).style.left);
    expect(left('a:website')).toBeLessThan(left('d:api'));
    expect(left('d:api')).toBeLessThan(left('d:jobs'));
    expect(left('d:jobs')).toBeLessThan(left('f:store.go'));
    expect(left('f:store.go')).toBeLessThan(left('t:graphs'));
  });

  it('asks for the details on a click and drills in on a double click, on the open button and on Enter', () => {
    draw();
    main('d:api').click();
    expect(calls.onSelect).toHaveBeenLastCalledWith('d:api');
    main('d:api').dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    expect(calls.onOpen).toHaveBeenLastCalledWith('d:api');
    card('d:jobs').querySelector<HTMLButtonElement>('.archb-card-open')!.click();
    expect(calls.onOpen).toHaveBeenLastCalledWith('d:jobs');
    expect(card('d:jobs').querySelector('.archb-card-open')!.getAttribute('aria-label')).toBe('Open Jobs');
    expect(key(main('d:api'), 'Enter').defaultPrevented).toBe(true);
    expect(calls.onOpen).toHaveBeenCalledTimes(3);
    // A file holds no card, so it has no open button, a double click does nothing, and Enter shows its details.
    expect(card('f:store.go').querySelector('.archb-card-open')).toBeNull();
    main('f:store.go').dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    key(main('f:store.go'), 'Enter');
    expect(calls.onOpen).toHaveBeenCalledTimes(3);
    expect(calls.onSelect).toHaveBeenLastCalledWith('f:store.go');
  });

  it('marks the selected card and makes its neighbours stand out', async () => {
    draw({ selected: 'd:jobs' });
    await settle();
    expect(main('d:jobs').getAttribute('aria-pressed')).toBe('true');
    expect(card('d:jobs').classList.contains('selected')).toBe(true);
    expect(card('d:api').classList.contains('quiet')).toBe(false);
    expect(card('f:store.go').classList.contains('quiet')).toBe(false);
    expect(card('a:website').classList.contains('quiet')).toBe(true);
    expect(card('t:graphs').classList.contains('quiet')).toBe(true);
    const strong = [...root.querySelectorAll('.archb-link.strong')].map((g) => g.getAttribute('data-from') + '>' + g.getAttribute('data-to'));
    expect(strong.sort()).toEqual(['d:api>d:jobs', 'd:jobs>f:store.go']);
    expect(root.querySelectorAll('.archb-link.quiet')).toHaveLength(2);
    // The pointer on another card moves the emphasis there.
    card('t:graphs').dispatchEvent(new MouseEvent('mouseenter'));
    await settle();
    expect(card('d:jobs').classList.contains('quiet')).toBe(true);
    expect(card('f:store.go').classList.contains('quiet')).toBe(false);
  });

  it('goes up with the button, and with Escape or Backspace once nothing is selected', async () => {
    draw({ selected: 'd:api' });
    const up = root.querySelector<HTMLButtonElement>('.archb-up')!;
    expect(up.getAttribute('aria-label')).toBe('Up to Studio');
    up.click();
    expect(calls.onUp).toHaveBeenCalledTimes(1);
    expect(key(main('d:api'), 'Escape').defaultPrevented).toBe(true);
    expect(calls.onSelect).toHaveBeenLastCalledWith(null);
    expect(calls.onUp).toHaveBeenCalledTimes(1);
    draw({ selected: null });
    await settle();
    expect(key(main('d:api'), 'Escape').defaultPrevented).toBe(true);
    expect(key(main('d:api'), 'Backspace').defaultPrevented).toBe(true);
    expect(calls.onUp).toHaveBeenCalledTimes(3);
  });

  it('leaves Escape to the page on the system view, where there is nothing to close and nowhere to go up', () => {
    draw({ board: sample({ breadcrumbs: [{ id: 'sys', label: 'Studio', kind: ArchitectureItemKind.SYSTEM }] }) });
    expect(root.querySelector<HTMLButtonElement>('.archb-up')!.disabled).toBe(true);
    expect(key(main('d:api'), 'Escape').defaultPrevented).toBe(false);
    expect(calls.onUp).not.toHaveBeenCalled();
    expect(calls.onSelect).not.toHaveBeenCalled();
  });

  it('moves the focus to the nearest card with the arrow keys, and keeps one card in the tab order', async () => {
    draw();
    expect([...root.querySelectorAll('.archb-card-main')].filter((b) => b.getAttribute('tabindex') === '0')).toHaveLength(1);
    expect(main('d:api').getAttribute('tabindex')).toBe('0');
    main('d:api').focus();
    await settle();
    expect(key(main('d:api'), 'ArrowRight').defaultPrevented).toBe(true);
    await settle();
    expect(document.activeElement).toBe(main('d:jobs'));
    expect(main('d:jobs').getAttribute('tabindex')).toBe('0');
    expect(main('d:api').getAttribute('tabindex')).toBe('-1');
    key(main('d:jobs'), 'ArrowRight'); await settle();
    key(main('f:store.go'), 'ArrowRight'); await settle();
    expect(document.activeElement).toBe(main('t:graphs'));
    key(main('t:graphs'), 'ArrowLeft'); await settle();
    expect(document.activeElement).toBe(main('f:store.go'));
    key(main('f:store.go'), 'Home'); await settle();
    expect(document.activeElement).toBe(main('d:api'));
    key(main('d:api'), 'End'); await settle();
    expect(document.activeElement).toBe(main('t:graphs'));
    // The card with the focus is emphasised like a card under the pointer.
    expect(card('d:api').classList.contains('quiet')).toBe(true);
    expect(calls.onSelect).not.toHaveBeenCalled();
  });

  it('shows marks with a number or an icon, and draws the rest quietly when asked', async () => {
    const marks = new Map<string, BoardMark>([['d:api', { tone: 'step', order: 1 }], ['d:jobs', { tone: 'current', order: 2, note: 'The job starts here.' }]]);
    draw({ marks, dimUnmarked: true });
    await settle();
    expect(card('d:api').dataset.mark).toBe('step');
    expect(card('d:api').querySelector('.archb-mark')!.textContent).toBe('1');
    expect(card('d:jobs').dataset.mark).toBe('current');
    expect(main('d:jobs').getAttribute('aria-label')).toContain('current step, number 2, The job starts here.');
    expect(main('d:api').getAttribute('aria-label')).toContain('step 1');
    expect(card('f:store.go').classList.contains('quiet')).toBe(true);
    expect(card('d:api').classList.contains('quiet')).toBe(false);
    const strong = () => [...root.querySelectorAll('.archb-link.strong')].map((g) => g.getAttribute('data-from') + '>' + g.getAttribute('data-to'));
    expect(strong()).toEqual(['d:api>d:jobs']);
    // The page can name the arrows of a flow itself.
    draw({ marks, dimUnmarked: true, markedLinks: new Set([linkKey('d:jobs', 'f:store.go')]) });
    await settle();
    expect(strong()).toEqual(['d:jobs>f:store.go']);
    draw({ marks: new Map([['t:graphs', { tone: 'answer' }], ['a:website', { tone: 'hit' }]]) });
    await settle();
    expect(card('t:graphs').querySelector('.archb-mark svg')).not.toBeNull();
    expect(main('t:graphs').getAttribute('aria-label')).toContain('named in the answer');
    expect(main('a:website').getAttribute('aria-label')).toContain('search result');
    expect(card('f:store.go').classList.contains('quiet')).toBe(false);
  });

  it('pages a large board', () => {
    draw({ board: sample({ page: 0, pages: 3, moreCards: 96 }) });
    const pager = root.querySelector('.archb-pager')!;
    expect(pager.textContent).toContain('Page 1 of 3');
    expect(pager.textContent).toContain('96 more cards');
    expect(pager.querySelector<HTMLButtonElement>('[aria-label="Previous cards"]')!.disabled).toBe(true);
    pager.querySelector<HTMLButtonElement>('.archb-pager-more')!.click();
    expect(calls.onPage).toHaveBeenLastCalledWith(1);
    draw({ board: sample({ page: 2, pages: 3 }) });
    expect(root.querySelector<HTMLButtonElement>('.archb-pager-more')!.disabled).toBe(true);
    root.querySelector<HTMLButtonElement>('.archb-pager [aria-label="Previous cards"]')!.click();
    expect(calls.onPage).toHaveBeenLastCalledWith(1);
    draw();
    expect(root.querySelector('.archb-pager')).toBeNull();
  });

  it('says how many outside cards were left out', () => {
    draw({ board: sample({ moreUsedBy: 4, moreUses: 1 }) });
    expect([...root.querySelectorAll('.archb-more')].map((n) => n.textContent)).toEqual(['4 more users not shown', '1 more used item not shown']);
  });

  it('draws each arrow with its line style, and opens its evidence on a click', () => {
    draw();
    const link = (from: string, to: string) => root.querySelector<SVGGElement>(`.archb-link[data-from="${from}"][data-to="${to}"]`)!;
    expect(root.querySelectorAll('.archb-link')).toHaveLength(4);
    expect(link('a:website', 'd:api').classList.contains('observed')).toBe(true);
    expect(link('d:api', 'd:jobs').classList.contains('inferred')).toBe(true);
    expect(link('d:jobs', 'f:store.go').classList.contains('mixed')).toBe(true);
    // The arrow that crosses a process boundary carries a mark, and the others do not.
    expect(link('a:website', 'd:api').querySelector('.archb-link-cross')).not.toBeNull();
    expect(root.querySelectorAll('.archb-link-cross')).toHaveLength(1);
    // More connections give a thicker line.
    const width = (from: string, to: string) => Number(link(from, to).querySelector('.archb-link-line')!.getAttribute('stroke-width'));
    expect(width('a:website', 'd:api')).toBeGreaterThan(width('f:store.go', 't:graphs'));
    expect(width('f:store.go', 't:graphs')).toBeGreaterThan(width('d:api', 'd:jobs'));
    expect(link('d:api', 'd:jobs').querySelector('.archb-link-line')!.getAttribute('marker-end')).toMatch(/^url\(#archb-arrow-/);
    link('d:jobs', 'f:store.go').querySelector('.archb-link-hit')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(calls.onLink).toHaveBeenLastCalledWith('d:jobs', 'f:store.go');
  });

  it('shows the label of an arrow under the pointer', async () => {
    draw();
    expect(root.querySelector('.archb-tip')).toBeNull();
    root.querySelector('.archb-link[data-from="a:website"] .archb-link-hit')!.dispatchEvent(new MouseEvent('mouseenter'));
    await settle();
    const tip = root.querySelector('.archb-tip')!;
    expect(tip.querySelector('b')!.textContent).toBe('Website → API');
    expect(tip.querySelector('span')!.textContent).toBe('GetArchitectureBoard, 12 connections, Remote calls 12, Observed, crosses a process boundary');
    expect(root.querySelector('.archb-link[data-from="a:website"]')!.classList.contains('strong')).toBe(true);
  });

  it('lists the arrows for the keyboard and a screen reader, with those of the current card in the tab order', async () => {
    draw({ selected: 'd:jobs' });
    await settle();
    const list = root.querySelector('.archb-linklist')!;
    expect(list.getAttribute('aria-label')).toBe('Links of this board');
    expect(list.querySelectorAll('button')).toHaveLength(4);
    expect(linkButton('API', 'Jobs').getAttribute('aria-label')).toBe('Link from API to Jobs, 1 connection, Calls 1, Inferred');
    expect(linkButton('store.go', 'graphs').getAttribute('aria-label')).toBe('Link from store.go to graphs, 5 connections, Store writes 3, Store reads 2, Observed');
    expect([...list.querySelectorAll('button')].filter((b) => b.tabIndex === 0).map((b) => b.getAttribute('aria-label')!.split(',')[0])).toEqual(['Link from API to Jobs', 'Link from Jobs to store.go']);
    // The focus on an arrow of the list draws that arrow as focused and shows its label.
    linkButton('Jobs', 'store.go').focus();
    await settle();
    expect(root.querySelector('.archb-link.focused')!.getAttribute('data-to')).toBe('f:store.go');
    expect(root.querySelector('.archb-tip b')!.textContent).toBe('Jobs → store.go');
    linkButton('Jobs', 'store.go').click();
    expect(calls.onLink).toHaveBeenLastCalledWith('d:jobs', 'f:store.go');
    // Escape gives the focus back to the card, and does not close the details yet.
    expect(key(linkButton('Jobs', 'store.go'), 'Escape').defaultPrevented).toBe(true);
    await settle();
    expect(document.activeElement).toBe(main('d:jobs'));
    expect(calls.onSelect).not.toHaveBeenCalled();
  });

  it('draws the selected arrow as selected', async () => {
    draw({ selectedLink: { from: 'd:api', to: 'd:jobs' } });
    await settle();
    expect(root.querySelector('.archb-link.selected')!.getAttribute('data-to')).toBe('d:jobs');
    expect(root.querySelector('.archb-tip b')!.textContent).toBe('API → Jobs');
    // Escape closes the evidence of the arrow.
    key(main('d:api'), 'Escape');
    expect(calls.onSelect).toHaveBeenLastCalledWith(null);
  });

  it('draws an arrow of the focus itself between the frame and an outside card', () => {
    const base = sample();
    draw({ board: sample({ links: [...base.links, { from: 'a:server', to: 't:graphs', basis: ArchitectureBasis.OBSERVED, connections: 1 }] }) });
    const own = root.querySelector('.archb-link[data-from="a:server"]')!;
    expect(own.getAttribute('data-to')).toBe('t:graphs');
    expect(linkButton('Server', 'graphs')).toBeDefined();
  });

  it('offers the breadcrumbs as a path to click', () => {
    draw();
    const crumbs = root.querySelector('nav.archb-crumbs')!;
    expect(crumbs.getAttribute('aria-label')).toBe('Path from the system view');
    expect(crumbs.querySelector('[aria-current="location"]')!.textContent).toBe('Server');
    crumbs.querySelector<HTMLButtonElement>('button')!.click();
    expect(calls.onCrumb).toHaveBeenLastCalledWith('sys');
  });

  it('zooms with the buttons and the keys, and fits', async () => {
    draw();
    const percent = () => root.querySelector('.archb-zoom .num')!.textContent;
    const world = () => root.querySelector<HTMLElement>('.archb-world')!.style.transform;
    expect(percent()).toBe('100%');
    root.querySelector<HTMLButtonElement>('[aria-label="Zoom in"]')!.click();
    await settle();
    expect(percent()).toBe('125%');
    expect(world()).toMatch(/^translate\(-?\d+px, -?\d+px\) scale\(1\.25\)$/);
    expect(key(main('d:api'), '-').defaultPrevented).toBe(true);
    key(main('d:api'), '-');
    await settle();
    expect(percent()).toBe('85%');
    key(main('d:api'), '+');
    key(main('d:api'), '0');
    await settle();
    expect(percent()).toBe('100%');
    // A key with the Control key belongs to the browser.
    const browser = new KeyboardEvent('keydown', { key: '+', ctrlKey: true, bubbles: true, cancelable: true });
    main('d:api').dispatchEvent(browser);
    expect(browser.defaultPrevented).toBe(false);
  });

  /** Gives the window of the board a size, which the test document does not have by itself. */
  function windowOf(width: number, height: number) {
    const scroller = (el: Element) => el.classList.contains('archb-scroll');
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return scroller(this) ? width : 0; });
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) { return scroller(this) ? height : 0; });
  }
  /** The picture: the place and the zoom of the camera, read from its transform, and its size in the layout. */
  const world = () => {
    const el = root.querySelector<HTMLElement>('.archb-world')!;
    const [, left, top, zoom] = /^translate\((-?[\d.]+)px, (-?[\d.]+)px\) scale\(([\d.]+)\)$/.exec(el.style.transform)!.map(Number) as [number, number, number, number];
    return { zoom, left, top, width: parseFloat(el.style.width), height: parseFloat(el.style.height), detail: el.dataset.detail, grow: Number(el.style.getPropertyValue('--archb-k')) };
  };
  const reduceMotion = (reduce: boolean) => vi.stubGlobal('matchMedia', (query: string) => ({ matches: reduce && query.includes('reduce'), addEventListener() {}, removeEventListener() {} }));
  /** A chain of cards that is far wider than any window. */
  const wide = (count: number) => sample({
    cards: Array.from({ length: count }, (_, i) => ({ id: 'c' + i, kind: ArchitectureItemKind.FILE, label: 'file-' + i + '.go', files: 1 })),
    usedBy: [], uses: [],
    links: Array.from({ length: count - 1 }, (_, i) => ({ from: 'c' + i, to: 'c' + (i + 1), basis: ArchitectureBasis.OBSERVED, connections: 1 })),
  });

  it('knows the zoom that shows a whole picture, and how a board opens', () => {
    expect(wholeZoom(0, 0, 900, 500)).toBe(1);
    expect(wholeZoom(1064, 564, 500, 250)).toBe(1);
    expect(wholeZoom(1064, 564, 2000, 500)).toBe(0.5);
    expect(wholeZoom(1064, 564, 1000, 1000)).toBe(0.5);
    expect(openingZoom(1064, 564, 2000, 500)).toEqual({ zoom: 0.5, whole: true });
    // Too wide for a readable zoom: the height decides, up to 70 percent.
    expect(openingZoom(1064, 564, 4000, 500)).toEqual({ zoom: 0.7, whole: false });
    expect(openingZoom(1064, 564, 4000, 1000)).toEqual({ zoom: 0.5, whole: false });
    // Too large in both directions.
    expect(openingZoom(1064, 564, 4000, 2000)).toEqual({ zoom: 0.5, whole: false });
  });

  it('opens a board with every card inside the window, in the middle of it, and Fit does the same', async () => {
    windowOf(700, 520);
    draw();
    await settle();
    const at = world();
    expect(at.zoom).toBeLessThan(1);
    expect(at.zoom).toBeGreaterThanOrEqual(0.4);
    // The whole picture is inside the window with the space around it, and it is centred in both directions.
    expect(at.width * at.zoom).toBeLessThanOrEqual(700 - 64);
    expect(at.height * at.zoom).toBeLessThanOrEqual(520 - 64);
    expect(Math.abs(at.left - (700 - at.width * at.zoom) / 2)).toBeLessThanOrEqual(1);
    expect(Math.abs(at.top - (520 - at.height * at.zoom) / 2)).toBeLessThanOrEqual(1);
    // The window does not scroll. Only the camera moves the picture.
    expect(root.querySelector('.archb-surface')).toBeNull();
    expect(root.querySelector('.archb-beyond')).toBeNull();
    // After a zoom by hand, Fit returns to the same picture.
    root.querySelector<HTMLButtonElement>('[aria-label="Zoom in"]')!.click();
    await settle();
    expect(world().zoom).toBeGreaterThan(at.zoom);
    [...root.querySelectorAll<HTMLButtonElement>('.archb-zoom button')].find((b) => b.textContent === 'Fit')!.click();
    await settle();
    expect(world()).toEqual(at);
  });

  it('opens a board that is too large on its left side, and says that more lies to the right', async () => {
    reduceMotion(true);
    windowOf(700, 520);
    draw({ board: wide(24) });
    await settle();
    const at = world();
    expect(at.width * at.zoom).toBeGreaterThan(700);
    expect(at.zoom).toBeGreaterThanOrEqual(0.4);
    // The left edge of the picture is at the edge of the window, with the usual room.
    expect(at.left).toBe(32);
    const hint = root.querySelector<HTMLButtonElement>('.archb-foot .archb-beyond')!;
    expect(hint.textContent).toBe('More of the map lies to the right');
    hint.click();
    await settle();
    // The picture moves left by four fifths of the window.
    expect(world().left).toBe(32 - 560);
    expect(world().top).toBe(at.top);
    expect(root.querySelector('.archb-beyond')).toBeNull();
    // Fit shows all of it, below the readable zoom when that is what it takes.
    [...root.querySelectorAll<HTMLButtonElement>('.archb-zoom button')].find((b) => b.textContent === 'Fit')!.click();
    await settle();
    expect(world().width * world().zoom).toBeLessThanOrEqual(700 - 64);
  });

  it('keeps the texts of a card readable when the picture is small, and drops the summary when there is no room', async () => {
    draw();
    expect(world().detail).toBe('full');
    expect(world().grow).toBe(1);
    const name = main('d:jobs').getAttribute('aria-label');
    const line = () => Number(root.querySelector('.archb-link[data-from="a:website"] .archb-link-line')!.getAttribute('stroke-width'));
    const thick = line();
    key(main('d:api'), '-');
    key(main('d:api'), '-');
    await settle();
    // At 70 percent the texts are enlarged inside the picture by one divided by the zoom.
    expect(root.querySelector('.archb-zoom .num')!.textContent).toBe('70%');
    expect(world().detail).toBe('compact');
    expect(world().grow).toBeCloseTo(1 / 0.7, 2);
    expect(line()).toBeGreaterThan(thick);
    key(main('d:api'), '-');
    key(main('d:api'), '-');
    key(main('d:api'), '-');
    await settle();
    expect(root.querySelector('.archb-zoom .num')!.textContent).toBe('40%');
    expect(world().detail).toBe('label');
    expect(world().grow).toBe(2.5);
    key(main('d:api'), '-');
    await settle();
    // Below the readable zoom the texts shrink with the picture.
    expect(world().grow).toBe(2.5);
    // The card still holds its marks, and its accessible name says everything.
    expect(card('d:jobs').querySelector('.archb-card-status')!.textContent).toBe('Legacy');
    expect(card('d:jobs').querySelector('.archb-card-flag.findings')!.textContent).toBe('2');
    expect(main('d:jobs').getAttribute('aria-label')).toBe(name);
  });

  it('explains the line styles in an island in the corner, outside the picture, with the zoom under it', () => {
    draw();
    const legend = root.querySelector('.archb-corner .archb-island[role="group"][aria-label="Line styles"]')!;
    expect(legend.textContent).toBe('ObservedInferredCrosses a process boundary');
    expect(root.querySelector('.archb-scroll .archb-legend')).toBeNull();
    expect(root.querySelector('.archb-corner .archb-zoom')).not.toBeNull();
    // The way onward and the pages have an island only while there is more to show.
    expect(root.querySelector('.archb-foot')).toBeNull();
    draw({ board: sample({ page: 0, pages: 3, moreCards: 96 }) });
    expect(root.querySelector('.archb-corner .archb-foot[data-more] .archb-pager')).not.toBeNull();
  });

  it('pans on a plain wheel, in pixels, lines and pages, and zooms around the pointer on a wheel with the Control key', async () => {
    windowOf(700, 520);
    draw();
    await settle();
    const scroll = root.querySelector<HTMLElement>('.archb-scroll')!;
    const wheel = (init: WheelEventInit) => { const e = new WheelEvent('wheel', { bubbles: true, cancelable: true, ...init }); scroll.dispatchEvent(e); return e; };
    const at = world();
    expect(wheel({ deltaX: 20, deltaY: 30 }).defaultPrevented).toBe(true);
    await settle();
    expect([world().left, world().top]).toEqual([at.left - 20, at.top - 30]);
    // Three lines of sixteen pixels.
    wheel({ deltaY: -3, deltaMode: 1 });
    await settle();
    expect(world().top).toBe(at.top - 30 + 48);
    // The Shift key turns a wheel with one direction sideways.
    wheel({ deltaY: 10, shiftKey: true });
    await settle();
    expect(world().left).toBe(at.left - 30);
    expect(wheel({ deltaY: -200, ctrlKey: true }).defaultPrevented).toBe(true);
    await settle();
    expect(parseInt(root.querySelector('.archb-zoom .num')!.textContent!, 10)).toBeGreaterThan(Math.round(at.zoom * 100));
  });

  it('brings the selected card into sight, smoothly unless the person asked for reduced motion', async () => {
    const ends: { left: number; top: number }[] = [];
    for (const reduce of [false, true]) {
      reduceMotion(reduce);
      windowOf(320, 240);
      draw();
      await settle();
      const start = world();
      draw({ selected: 't:graphs' });
      await settle();
      const early = world();
      await new Promise((done) => setTimeout(done, 400));
      const end = world();
      ends.push({ left: end.left, top: end.top });
      // The store stands at the right end of the picture, so the picture moves to the left.
      expect(end.left).toBeLessThan(start.left);
      // With reduced motion the picture is at its end at once. Otherwise it is on its way.
      if (reduce) expect(early).toEqual(end);
      else expect(early.left === end.left && early.top === end.top).toBe(false);
      render(null, root);
      vi.restoreAllMocks();
    }
    expect(ends[0]).toEqual(ends[1]);
  });

  it('shows a loading state, an empty state, and a board that stays readable while the next one loads', () => {
    draw({ board: null, busy: true });
    expect(root.querySelector('.archb-state[role="status"]')!.textContent).toBe('Loading the map…');
    expect(root.querySelector('.archb-stage')!.getAttribute('aria-busy')).toBe('true');
    draw({ board: null, busy: false });
    expect(root.querySelector('.archb-state')!.textContent).toBe('No map');
    draw({ board: sample({ cards: [], usedBy: [], uses: [], links: [] }) });
    expect(root.querySelector('.archb-state')!.textContent).toBe('No cardsThis board holds no card to show. A filter may hide them.');
    draw({ board: sample({ cards: [], usedBy: [], uses: [], links: [] }), empty: 'Every card is hidden by the filters.' });
    expect(root.querySelector('.archb-state')!.textContent).toContain('Every card is hidden by the filters.');
    draw({ busy: true });
    expect(root.querySelectorAll('.archb-card')).toHaveLength(5);
    expect(root.querySelector('.archb-busy')!.textContent).toBe('Loading the map…');
  });

  it('puts the controls of the page into a rail on the left, its state beside the path, and its guide into a card', () => {
    draw({ toolbar: h('button', { type: 'button', id: 'page-control' }, 'Tour'), head: h('span', { id: 'page-head' }), dock: h('section', { id: 'page-guide' }) });
    expect(root.querySelector('.archb-tools[data-island="left"] #page-control')).not.toBeNull();
    expect(root.querySelector('.archb-bar[data-island="top"] #page-head')).not.toBeNull();
    expect(root.querySelector('.archb-dock #page-guide')).not.toBeNull();
    // The islands come before the picture, so the keyboard reaches the tools first.
    const stage = root.querySelector('.archb-stage')!;
    expect([...stage.children].map((el) => el.className.split(' ')[0])).toEqual(expect.arrayContaining(['archb-bar', 'archb-tools', 'archb-dock', 'archb-scroll', 'archb-corner']));
    expect([...stage.children].findIndex((el) => el.classList.contains('archb-tools'))).toBeLessThan([...stage.children].findIndex((el) => el.classList.contains('archb-scroll')));
  });

  it('pans with a drag of the mouse on the background, and closes the details on a plain click there', async () => {
    draw({ selected: 'd:api' });
    await settle();
    const scroll = root.querySelector<HTMLElement>('.archb-scroll')!;
    const pointer = (type: string, x: number, y: number, target: Element = scroll) => {
      // A browser reports the held button while the mouse moves.
      const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0, buttons: type === 'pointerup' ? 0 : 1 });
      Object.assign(e, { pointerId: 1, pointerType: 'mouse' });
      target.dispatchEvent(e);
    };
    const at = world();
    pointer('pointerdown', 200, 200); pointer('pointermove', 160, 170);
    await settle();
    expect([world().left, world().top]).toEqual([at.left - 40, at.top - 30]);
    pointer('pointerup', 160, 170);
    expect(calls.onSelect).not.toHaveBeenCalled();
    pointer('pointerdown', 200, 200); pointer('pointerup', 200, 200);
    expect(calls.onSelect).toHaveBeenLastCalledWith(null);
  });

  it('pans with a drag that starts on a card, and drops the click that ends the drag', async () => {
    draw();
    await settle();
    const target = main('d:jobs');
    const pointer = (type: string, x: number, y: number) => {
      // A browser reports the held button while the mouse moves.
      const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0, buttons: type === 'pointerup' ? 0 : 1 });
      Object.assign(e, { pointerId: 2, pointerType: 'mouse' });
      target.dispatchEvent(e);
    };
    const at = world();
    // A move shorter than the threshold is still a click.
    pointer('pointerdown', 100, 100); pointer('pointermove', 102, 101); pointer('pointerup', 102, 101);
    target.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 }));
    expect(calls.onSelect).toHaveBeenLastCalledWith('d:jobs');
    expect(world()).toEqual(at);
    calls.onSelect.mockClear();
    pointer('pointerdown', 100, 100); pointer('pointermove', 60, 80); pointer('pointerup', 60, 80);
    target.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 }));
    await settle();
    expect([world().left, world().top]).toEqual([at.left - 40, at.top - 20]);
    expect(calls.onSelect).not.toHaveBeenCalled();
    // A double click that counts the dropped click is no double click.
    target.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true, detail: 2 }));
    expect(calls.onOpen).not.toHaveBeenCalled();
  });
});
