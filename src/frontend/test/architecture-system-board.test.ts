import { describe, expect, it } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAreaKind, ArchitectureBasis, ArchitectureCardSchema, ArchitectureFlowSchema, ArchitectureHitSchema, ArchitectureItemKind, ArchitectureLinkKind,
  ArchitectureLinkSchema, ArchitectureSystemPartSchema, ArchitectureSystemSchema, type ArchitectureSystem, type ArchitectureSystemPart,
} from '@lgtm/api/architecture';
import { boardAddress, combinedAddress, combinedOf, pointOfText, textOfPoint, withAddress } from '../src/screens/architecture/system';
import { crossingFlows, flowGroups, flowRepositories, tourPlace, tourStep, type RepositoryFlows } from '../src/screens/architecture/system-flows';
import { isDeployable, librariesCard, MAX_COMBINED_HITS, mergeHits, OVERVIEW, partCard, repositoryCard, serviceCard, systemBoard, systemConnection } from '../src/screens/architecture/system-board';

/** An area of a board. A library is no deployable part, so the repositories of `sample` are one card each on the overview. */
const area = (id: string, label: string, files = 3, areaKind = ArchitectureAreaKind.LIBRARY, process = '') =>
  ({ id, kind: ArchitectureItemKind.AREA, label, areaKind, files, children: 2, process });

/**
 * A shop whose website and server call a notices service, a notices service with the same card names, and a repository
 * without a graph. No area is a deployable part, as in a map whose analysis named no program.
 */
function sample(): ArchitectureSystem {
  return create(ArchitectureSystemSchema, {
    parts: [
      { repositoryId: 'shop', name: 'Shop', board: {
        graphId: 'g-shop', focus: { id: 'sys', kind: ArchitectureItemKind.SYSTEM, label: 'Shop' },
        cards: [area('a:web', 'Website'), area('a:server', 'Server', 5)],
        links: [{ from: 'a:web', to: 'a:server', basis: ArchitectureBasis.OBSERVED, connections: 4, parts: [{ kind: ArchitectureLinkKind.HTTP, observed: 4 }] }],
      } },
      { repositoryId: 'notices', name: 'Notices', board: { graphId: 'g-notices', cards: [area('a:server', 'Server'), area('a:mail', 'Mail')] } },
      { repositoryId: 'empty', name: 'Empty', missing: true },
    ],
    links: [
      { fromRepositoryId: 'shop', from: 'a:server', toRepositoryId: 'notices', to: 'a:server', basis: ArchitectureBasis.INFERRED, kind: ArchitectureLinkKind.HTTP,
        label: 'POST /notices', connections: 1, calls: [{ path: 'server/approve.go', line: 47, method: 'POST', address: '${URL}/notices', endpoint: 'e:POST /notices', match: 'exact' }] },
      { fromRepositoryId: 'shop', from: 'a:web', toRepositoryId: 'notices', to: 'a:server', basis: ArchitectureBasis.INFERRED, kind: ArchitectureLinkKind.RPC,
        label: 'NoticeService.ListNotices', connections: 2, calls: [
          { path: 'web/api.ts', line: 70, address: 'notices.listNotices', endpoint: 'e:rpc /n.v1.NoticeService/ListNotices', match: 'exact', procedure: '/n.v1.NoticeService/ListNotices' },
          { path: 'web/api.ts', line: 80, address: 'notices.listNotices', endpoint: 'e:rpc /n.v1.NoticeService/ListNotices', match: 'exact', procedure: '/n.v1.NoticeService/ListNotices' },
        ] },
    ],
  });
}

describe('the boards of several repositories viewed together', () => {
  it('draws one card for each repository without deployable parts and one inferred arrow between two repositories, with every kind of call it gathers', () => {
    const { board, ends } = systemBoard(sample(), '');
    expect(board.focus?.id).toBe(OVERVIEW);
    expect(board.breadcrumbs.map((crumb) => crumb.label)).toEqual(['Shop + Notices + Empty']);
    expect(board.cards.map((card) => [card.id, card.label, card.children, card.files])).toEqual([
      [repositoryCard('shop'), 'Shop', 2, 8], [repositoryCard('notices'), 'Notices', 2, 6], [repositoryCard('empty'), 'Empty', 0, 0],
    ]);
    expect(board.cards[0]!.summary).toBe('Website, Server');
    expect(board.cards[2]!.summary).toBe('No saved graph');
    expect(board.links).toHaveLength(1);
    const arrow = board.links[0]!;
    expect([arrow.from, arrow.to, arrow.basis, arrow.connections, arrow.crossesProcess]).toEqual([repositoryCard('shop'), repositoryCard('notices'), ArchitectureBasis.INFERRED, 3, true]);
    expect(arrow.parts.map((part) => [part.kind, part.observed, part.inferred])).toEqual([[ArchitectureLinkKind.HTTP, 0, 1], [ArchitectureLinkKind.RPC, 0, 2]]);
    expect(ends.get(repositoryCard('notices'))).toEqual({ repositoryId: 'notices', card: null });
  });

  it('opens the group of a repository with its own board inside and the cards of the others around it', () => {
    const { board, ends } = systemBoard(sample(), 'shop');
    expect(board.focus?.label).toBe('Shop');
    expect(board.breadcrumbs.map((crumb) => crumb.id)).toEqual([OVERVIEW, repositoryCard('shop')]);
    expect(board.cards.map((card) => card.id)).toEqual([partCard('shop', 'a:web'), partCard('shop', 'a:server')]);
    // Two repositories hold a card a:server, and the card of the other repository carries its name.
    expect(board.uses.map((card) => [card.id, card.label])).toEqual([[partCard('notices', 'a:server'), 'Server · Notices']]);
    expect(board.usedBy).toEqual([]);
    expect(board.links.map((link) => [link.from, link.to, link.basis])).toEqual([
      [partCard('shop', 'a:web'), partCard('shop', 'a:server'), ArchitectureBasis.OBSERVED],
      [partCard('shop', 'a:server'), partCard('notices', 'a:server'), ArchitectureBasis.INFERRED],
      [partCard('shop', 'a:web'), partCard('notices', 'a:server'), ArchitectureBasis.INFERRED],
    ]);
    expect(ends.get(partCard('notices', 'a:server'))?.card?.id).toBe('a:server');

    // The group of the called repository shows its callers on the left.
    const notices = systemBoard(sample(), 'notices').board;
    expect(notices.usedBy.map((card) => card.label)).toEqual(['Server · Shop', 'Website · Shop']);
    expect(notices.uses).toEqual([]);
  });

  it('draws the overview for a repository without a graph or one that is not chosen', () => {
    expect(systemBoard(sample(), 'empty').board.focus?.id).toBe(OVERVIEW);
    expect(systemBoard(sample(), 'elsewhere').board.focus?.id).toBe(OVERVIEW);
  });

  it('lists the calls behind an arrow as inferred connections, with the place of each call as its evidence', () => {
    const composed = systemBoard(sample(), '');
    const connection = systemConnection(composed, sample(), repositoryCard('shop'), repositoryCard('notices'))!;
    expect(connection.total).toBe(3);
    expect(connection.connections.map((one) => [one.from?.label, one.to?.label, one.kind, one.basis, one.label, one.evidence[0]?.path, one.evidence[0]?.line])).toEqual([
      ['Server · Shop', 'Server · Notices', ArchitectureLinkKind.HTTP, ArchitectureBasis.INFERRED, 'POST ${URL}/notices', 'server/approve.go', 47],
      ['Website · Shop', 'Server · Notices', ArchitectureLinkKind.RPC, ArchitectureBasis.INFERRED, '/n.v1.NoticeService/ListNotices', 'web/api.ts', 70],
      ['Website · Shop', 'Server · Notices', ArchitectureLinkKind.RPC, ArchitectureBasis.INFERRED, '/n.v1.NoticeService/ListNotices', 'web/api.ts', 80],
    ]);
    expect(connection.connections[1]!.reason).toBe('Both repositories name the procedure /n.v1.NoticeService/ListNotices.');
    expect(systemConnection(composed, sample(), repositoryCard('notices'), repositoryCard('shop'))).toBeNull();
  });
});

describe('the search and the address of a combined view', () => {
  const hit = (id: string, label: string, path: string, boardId: string, root = 'sys') => create(ArchitectureHitSchema, {
    card: { id, kind: ArchitectureItemKind.FILE, label, path }, boardId,
    breadcrumbs: [{ id: root, label: 'Own system', kind: ArchitectureItemKind.SYSTEM }, { id: boardId, label: 'Store', kind: ArchitectureItemKind.AREA }],
  });

  it('joins the hits of the chosen repositories into one ranked list, and every hit names its repository', () => {
    const merged = mergeHits([
      { repositoryId: 'shop', name: 'Shop', total: 2, hits: [hit('f:store/db.go', 'Database connection', 'store/db.go', 'a:store'), hit('f:web/db-panel.tsx', 'db panel', 'web/db-panel.tsx', 'a:web')] },
      { repositoryId: 'notices', name: 'Notices', total: 1, hits: [hit('f:store/db.go', 'Database connection', 'store/db.go', 'a:mail')] },
    ], 'db');
    // A label that starts with the word ranks first, and two equal hits keep the order of the repositories.
    expect(merged.hits.map((one) => [one.card!.id, one.card!.label, one.breadcrumbs.map((crumb) => crumb.label)])).toEqual([
      [partCard('shop', 'f:web/db-panel.tsx'), 'db panel', ['Shop', 'Store']],
      [partCard('shop', 'f:store/db.go'), 'Database connection', ['Shop', 'Store']],
      [partCard('notices', 'f:store/db.go'), 'Database connection', ['Notices', 'Store']],
    ]);
    expect(merged.total).toBe(3);
    // Each shown hit leads back to its own repository and to the hit of that repository's own search.
    expect(merged.picks.get(partCard('notices', 'f:store/db.go'))).toMatchObject({ repositoryId: 'notices', hit: { boardId: 'a:mail', card: { id: 'f:store/db.go' } } });
    expect(merged.picks.get(partCard('shop', 'f:store/db.go'))).toMatchObject({ repositoryId: 'shop', hit: { boardId: 'a:store' } });
  });

  it('holds at most a bounded number of hits, and counts every match of every repository', () => {
    const many = (repositoryId: string) => ({ repositoryId, name: repositoryId, total: 90,
      hits: Array.from({ length: 40 }, (_, i) => hit(`f:file${i}.go`, `file ${i}`, `file${i}.go`, 'a:store')) });
    const merged = mergeHits([many('one'), many('two')], 'file');
    expect(merged.hits).toHaveLength(MAX_COMBINED_HITS);
    expect(merged.picks.size).toBe(MAX_COMBINED_HITS);
    expect(merged.total).toBe(180);
    expect(mergeHits([], 'file')).toMatchObject({ hits: [], total: 0 });
  });

  it('keeps the combined view in the address of a board, and leads back to the same repositories and group', () => {
    const context = { ids: ['shop', 'notices', 'mail'], group: 'notices' };
    const address = boardAddress('notices', null, { at: 'a:mail', item: 'f:store/db.go' }, context);
    expect(address).toBe('/r/notices/design/architecture?at=a%3Amail&item=f%3Astore%2Fdb.go&combined=shop%2Cnotices%2Cmail&cgroup=notices');
    const query = new URLSearchParams(address.split('?')[1]);
    expect(combinedOf(query)).toEqual(context);
    expect(combinedAddress(combinedOf(query)!)).toBe('/r/shop/design/architecture?with=notices%2Cmail&group=notices');
    expect(combinedAddress({ ids: ['shop', 'notices'], group: '' })).toBe('/r/shop/design/architecture?with=notices');
    // A board that was not opened from a combined view, or names one repository only, has no way back.
    expect(combinedOf(new URLSearchParams('at=a%3Amail'))).toBeNull();
    expect(combinedOf(new URLSearchParams('combined=shop'))).toBeNull();
    // A new choice of repositories leaves the old combined view behind.
    expect(withAddress('/r/notices/design/architecture', query, [])).toBe('/r/notices/design/architecture?at=a%3Amail&item=f%3Astore%2Fdb.go');
  });
});

/**
 * A website, a backend with an interface and a worker, a third repository with a worker of the same name, and a chosen
 * repository without a saved graph. The website's request is answered in a shared folder of the backend, whose file runs
 * in the interface, so the server names the interface as the part that answers it.
 */
function deployed(): ArchitectureSystem {
  return create(ArchitectureSystemSchema, {
    parts: [
      { repositoryId: 'storefront', name: 'Storefront', board: { graphId: 'g-store', cards: [
        area('a:web', 'Website', 4, ArchitectureAreaKind.INTERFACE, 'Storefront website'), area('a:ui', 'Shared components', 2),
      ] } },
      { repositoryId: 'billing', name: 'Billing', board: {
        graphId: 'g-billing',
        cards: [area('a:api', 'API', 2, ArchitectureAreaKind.SERVICE, 'Order interface'), area('a:worker', 'Worker', 1, ArchitectureAreaKind.WORKER, 'Billing worker'), area('a:orders', 'Order rules', 2)],
        links: [
          { from: 'a:api', to: 'a:worker', basis: ArchitectureBasis.OBSERVED, connections: 1, parts: [{ kind: ArchitectureLinkKind.QUEUE, observed: 1 }] },
          { from: 'a:api', to: 'a:orders', basis: ArchitectureBasis.OBSERVED, connections: 1, parts: [{ kind: ArchitectureLinkKind.CALL, observed: 1 }] },
        ],
      } },
      { repositoryId: 'ledger', name: 'Ledger', board: { graphId: 'g-ledger', cards: [area('a:worker', 'Worker', 1, ArchitectureAreaKind.WORKER, 'Ledger worker')] } },
      { repositoryId: 'fieldnotes', name: 'Fieldnotes', missing: true },
    ],
    links: [
      { fromRepositoryId: 'storefront', from: 'a:web', fromPart: 'a:web', toRepositoryId: 'billing', to: 'a:orders', toPart: 'a:api', basis: ArchitectureBasis.INFERRED,
        kind: ArchitectureLinkKind.HTTP, label: 'POST /orders', connections: 1,
        calls: [{ path: 'web/src/api/orders.ts', line: 9, method: 'POST', address: '${ORDERS_URL}/orders', endpoint: 'e:POST /orders', match: 'exact' }] },
    ],
  });
}

describe('the deployable parts of several repositories on the overview', () => {
  it('draws one card for each deployable part, named with its repository, and the arrow of a request on the part that answers it', () => {
    const { board: all, ends } = systemBoard(deployed(), '');
    // The parts and the whole repositories. The shared libraries have tests of their own below.
    const board = { cards: all.cards.filter((card) => card.areaKind !== ArchitectureAreaKind.LIBRARY), links: all.links.filter((link) => !/a:(ui|orders)$/.test(link.to)) };
    expect(board.cards.map((card) => [card.id, card.label])).toEqual([
      [partCard('storefront', 'a:web'), 'Website · Storefront'],
      [partCard('billing', 'a:api'), 'API · Billing'],
      [partCard('billing', 'a:worker'), 'Worker · Billing'],
      [partCard('ledger', 'a:worker'), 'Worker · Ledger'],
      [repositoryCard('fieldnotes'), 'Fieldnotes'],
    ]);
    // Two parts of the same name stay two cards, and each leads to its own repository.
    expect(ends.get(partCard('billing', 'a:worker'))).toMatchObject({ repositoryId: 'billing', card: { id: 'a:worker' } });
    expect(ends.get(partCard('ledger', 'a:worker'))).toMatchObject({ repositoryId: 'ledger', card: { id: 'a:worker' } });
    expect(board.cards[4]!.summary).toBe('No saved graph');
    // The arrow inside Billing between its own parts, and the request of the website, which ends on the interface and not on the worker.
    expect(board.links.map((link) => [link.from, link.to, link.basis])).toEqual([
      [partCard('billing', 'a:api'), partCard('billing', 'a:worker'), ArchitectureBasis.OBSERVED],
      [partCard('storefront', 'a:web'), partCard('billing', 'a:api'), ArchitectureBasis.INFERRED],
    ]);
  });

  it('draws the whole repository for an end that names no part, and keeps the deployable parts beside it', () => {
    const system = deployed();
    system.links[0]!.toPart = '';
    const { board } = systemBoard(system, '');
    const whole = board.cards.find((card) => card.id === repositoryCard('billing'))!;
    expect([whole.label, whole.summary]).toEqual(['Billing', 'Order rules']);
    expect(board.links.at(-1)).toMatchObject({ from: partCard('storefront', 'a:web'), to: repositoryCard('billing') });
    expect(board.cards.some((card) => card.id === partCard('billing', 'a:api'))).toBe(true);
  });

  it('counts as deployable an area of the kind interface, service or worker, or an area of no kind that runs in a process', () => {
    expect(isDeployable(create(ArchitectureCardSchema, area('a', 'A', 1, ArchitectureAreaKind.WORKER)))).toBe(true);
    expect(isDeployable(create(ArchitectureCardSchema, area('a', 'A', 1, ArchitectureAreaKind.UNSPECIFIED, 'Website')))).toBe(true);
    expect(isDeployable(create(ArchitectureCardSchema, area('a', 'A', 1, ArchitectureAreaKind.UNSPECIFIED)))).toBe(false);
    expect(isDeployable(create(ArchitectureCardSchema, area('a', 'A', 1, ArchitectureAreaKind.LIBRARY, 'Website')))).toBe(false);
    expect(isDeployable(create(ArchitectureCardSchema, { id: 'f:a.go', kind: ArchitectureItemKind.FILE, label: 'a', process: 'Website' }))).toBe(false);
  });

  it('keeps the selection and the place of the canvas of a combined view in the address of a board, and leaves them behind for a new choice', () => {
    const context = { ids: ['storefront', 'billing', 'ledger'], group: '', sel: partCard('ledger', 'a:worker'), view: '120,-40,0.8' };
    const address = boardAddress('ledger', null, { at: 'a:worker' }, context);
    const query = new URLSearchParams(address.split('?')[1]);
    expect(combinedOf(query)).toEqual(context);
    expect(combinedAddress(combinedOf(query)!)).toBe('/r/storefront/design/architecture?with=billing%2Cledger&sel=ledger+a%3Aworker&view=120%2C-40%2C0.8');
    const page = new URLSearchParams(combinedAddress(context).split('?')[1]);
    expect(withAddress('/r/storefront/design/architecture', page, ['billing'])).toBe('/r/storefront/design/architecture?with=billing');
    expect(pointOfText(textOfPoint({ cx: 120, cy: -40, k: 0.8 }))).toEqual({ cx: 120, cy: -40, k: 0.8 });
    expect([pointOfText(''), pointOfText('1,2'), pointOfText('1,2,0'), pointOfText('a,b,c')]).toEqual([null, null, null, null]);
  });
});

describe('the flows and the tour across repositories', () => {
  const step = (itemId: string, label: string, process = '') => ({ itemId, label, process, note: '', evidence: [] });
  const flow = (id: string, title: string, steps: ReturnType<typeof step>[]) => create(ArchitectureFlowSchema, { id, title, steps });
  const saved = (): RepositoryFlows[] => [
    { repositoryId: 'storefront', name: 'Storefront', flows: [
      flow('checkout', 'Place an order', [step('s:web/src/checkout.tsx#submitOrder', 'submitOrder'), step('s:web/src/api/orders.ts#placeOrder', 'placeOrder')]),
    ] },
    { repositoryId: 'billing', name: 'Billing', flows: [
      flow('store-order', 'Store an order', [step('e:POST /orders', 'POST /orders'), step('s:internal/orders/handler.go#PlaceOrder', 'PlaceOrder'), step('t:orders', 'Orders')]),
      // A flow named like the website's, which starts at no endpoint that a call reaches.
      flow('settle', 'Place an order', [step('s:cmd/worker/main.go#SettleOrders', 'SettleOrders')]),
    ] },
    { repositoryId: 'ledger', name: 'Ledger', flows: [flow('checkout', 'Place an order', [step('s:cmd/worker/main.go#BookOrder', 'BookOrder')])] },
  ];

  it('continues a flow of one repository with the flow of another only across a call that the server linked, and every step names its repository', () => {
    const crossing = crossingFlows(deployed(), saved());
    expect(crossing.map((one) => [one.id, one.title])).toEqual([['storefront/checkout>billing/store-order', 'Place an order → Store an order']]);
    expect(crossing[0]!.steps.map((one) => [one.name, one.step.label, one.crossing])).toEqual([
      ['Storefront', 'submitOrder', false], ['Storefront', 'placeOrder', false],
      ['Billing', 'POST /orders', true], ['Billing', 'PlaceOrder', false], ['Billing', 'Orders', false],
    ]);
    expect(crossing[0]!.steps.map((one) => [one.flowId, one.index])).toEqual([['checkout', 0], ['checkout', 1], ['store-order', 0], ['store-order', 1], ['store-order', 2]]);
    expect(flowRepositories(crossing[0]!.id)).toEqual(['storefront', 'billing']);
  });

  it('joins no two flows whose names match when no linked call joins them', () => {
    const system = deployed();
    system.links = [];
    expect(crossingFlows(system, saved())).toEqual([]);
    // The website's flow ends at another file than the call, so the call joins nothing.
    const elsewhere = saved();
    elsewhere[0]!.flows[0]!.steps.pop();
    expect(crossingFlows(deployed(), elsewhere)).toEqual([]);
  });

  it('drops the steps and the crossing flows of a repository that is no longer chosen, and adds none for one without a saved graph', () => {
    const system = deployed();
    system.parts = system.parts.filter((part) => part.repositoryId !== 'billing');
    expect(crossingFlows(system, saved().filter((one) => one.repositoryId !== 'billing'))).toEqual([]);
    const missing = deployed();
    missing.parts[1] = create(ArchitectureSystemPartSchema, { repositoryId: 'billing', name: 'Billing', missing: true });
    expect(crossingFlows(missing, saved())).toEqual([]);
    // The address keeps the step of a crossing flow while both of its repositories stay, and drops it with one of them.
    const query = new URLSearchParams('with=billing%2Cledger&xflow=storefront%2Fcheckout%3Ebilling%2Fstore-order&xstep=3');
    expect(withAddress('/r/storefront/design/architecture', query, ['billing'])).toBe('/r/storefront/design/architecture?with=billing&xflow=storefront%2Fcheckout%3Ebilling%2Fstore-order&xstep=3');
    expect(withAddress('/r/storefront/design/architecture', query, ['ledger'])).toBe('/r/storefront/design/architecture?with=ledger');
  });

  it('groups the list of flows by repository, with the crossing flows in their own group, and steps the tour through every crossing flow', () => {
    const crossing = crossingFlows(deployed(), saved());
    expect(flowGroups(saved(), crossing, 'Across').map((group) => [group.name, group.flows.map((one) => one.title)])).toEqual([
      ['Storefront', ['Place an order']], ['Billing', ['Store an order', 'Place an order']], ['Ledger', ['Place an order']],
      ['Across', ['Place an order → Store an order']],
    ]);
    const two = [...crossing, { ...crossing[0]!, id: 'second', steps: crossing[0]!.steps.slice(0, 2) }];
    expect(tourPlace(two, 'second', 9)).toEqual({ flow: 1, step: 1 });
    expect(tourPlace(two, 'gone', 0)).toBeNull();
    expect(tourStep(two, { flow: 0, step: 4 }, 1)).toEqual({ flow: 1, step: 0 });
    expect(tourStep(two, { flow: 1, step: 0 }, -1)).toEqual({ flow: 0, step: 4 });
    expect(tourStep(two, { flow: 1, step: 1 }, 1)).toBeNull();
    expect(tourStep(two, { flow: 0, step: 0 }, -1)).toBeNull();
  });
});

/**
 * The repositories of `deployed`, with the stores and the hosts that their system views use. Storefront and Billing call
 * the same host. Ledger calls another host with the same label, and holds a store with the label of a store of Billing.
 * Storefront also uses a package, which is a dependency and no external service.
 */
function withOutside(): ArchitectureSystem {
  const system = deployed();
  const host = (id: string, label: string) => ({ id: 'x:host:' + id, kind: ArchitectureItemKind.EXTERNAL, label, detailKind: 'host' });
  const store = (id: string, label: string) => ({ id: 't:' + id, kind: ArchitectureItemKind.STORE, label, detailKind: 'table' });
  const uses = (from: string, to: string, kind = ArchitectureLinkKind.EXTERNAL) => ({ from, to, basis: ArchitectureBasis.OBSERVED, connections: 1, parts: [{ kind, observed: 1 }] });
  const [storefront, billing, ledger] = system.parts as [ArchitectureSystemPart, ArchitectureSystemPart, ArchitectureSystemPart];
  storefront.board!.uses = [host('api.payments.example', 'Payments'), { id: 'x:npm:preact', kind: ArchitectureItemKind.EXTERNAL, label: 'preact', detailKind: 'package' }]
    .map((one) => create(ArchitectureCardSchema, one));
  storefront.board!.links = [uses('a:web', 'x:host:api.payments.example'), uses('a:web', 'x:npm:preact'), uses('a:web', 'a:ui', ArchitectureLinkKind.IMPORT)].map((one) => create(ArchitectureLinkSchema, one));
  billing.board!.uses = [store('orders', 'Orders'), host('api.payments.example', 'Payment provider')].map((one) => create(ArchitectureCardSchema, one));
  billing.board!.links.push(...[uses('a:orders', 't:orders', ArchitectureLinkKind.STORE_WRITE), uses('a:api', 'x:host:api.payments.example')].map((one) => create(ArchitectureLinkSchema, one)));
  ledger.board!.uses = [store('orders', 'Orders'), host('payments.ledger.example', 'Payments')].map((one) => create(ArchitectureCardSchema, one));
  ledger.board!.links = [uses('a:worker', 't:orders', ArchitectureLinkKind.STORE_READ), uses('a:worker', 'x:host:payments.ledger.example')].map((one) => create(ArchitectureLinkSchema, one));
  return system;
}

describe('the shared libraries, stores and external services on the overview', () => {
  const outside = (board: { cards: { id: string; label: string }[] }) => board.cards.filter((card) => !/^(storefront|billing|ledger) a:(web|api|worker)$|^repository /.test(card.id))
    .map((card) => [card.id, card.label]);
  const arrows = (board: { links: { from: string; to: string }[] }, to: string) => board.links.filter((link) => link.to === to).map((link) => link.from);

  it('joins the host that two repositories call into one card with an arrow from each, and keeps apart what only shares a label', () => {
    const { board, ends } = systemBoard(withOutside(), '');
    expect(outside(board)).toEqual([
      [partCard('storefront', 'a:ui'), 'Shared components · Storefront'],
      [serviceCard('x:host:api.payments.example'), 'Payments · Storefront + Billing'],
      [partCard('billing', 'a:orders'), 'Order rules · Billing'],
      [partCard('billing', 't:orders'), 'Orders · Billing'],
      [partCard('ledger', 't:orders'), 'Orders · Ledger'],
      [serviceCard('x:host:payments.ledger.example'), 'Payments · Ledger'],
    ]);
    expect(board.cards.find((card) => card.id === serviceCard('x:host:api.payments.example'))!.summary).toBe('Called by Storefront, Billing.');
    expect(arrows(board, serviceCard('x:host:api.payments.example'))).toEqual([partCard('storefront', 'a:web'), partCard('billing', 'a:api')]);
    expect(arrows(board, serviceCard('x:host:payments.ledger.example'))).toEqual([partCard('ledger', 'a:worker')]);
    expect(arrows(board, partCard('billing', 't:orders'))).toEqual([partCard('billing', 'a:orders')]);
    expect(arrows(board, partCard('ledger', 't:orders'))).toEqual([partCard('ledger', 'a:worker')]);
    expect(arrows(board, partCard('storefront', 'a:ui'))).toEqual([partCard('storefront', 'a:web')]);
    // A package is a dependency, not an external service.
    expect(board.cards.some((card) => card.id.includes('x:npm:preact'))).toBe(false);
    expect(ends.get(partCard('ledger', 't:orders'))).toMatchObject({ repositoryId: 'ledger', card: { id: 't:orders' } });
  });

  it('keeps a shared card while another chosen repository calls it, and drops it with the last one', () => {
    const without = (system: ArchitectureSystem, id: string) => {
      system.parts = system.parts.filter((part) => part.repositoryId !== id);
      system.links = system.links.filter((link) => link.fromRepositoryId !== id && link.toRepositoryId !== id);
      return system;
    };
    const noBilling = systemBoard(without(withOutside(), 'billing'), '').board;
    expect(noBilling.cards.find((card) => card.id === serviceCard('x:host:api.payments.example'))).toMatchObject({ label: 'Payments · Storefront', summary: '' });
    expect(arrows(noBilling, serviceCard('x:host:api.payments.example'))).toEqual([partCard('storefront', 'a:web')]);
    const neither = systemBoard(without(without(withOutside(), 'billing'), 'storefront'), '').board;
    expect(neither.cards.some((card) => card.id === serviceCard('x:host:api.payments.example'))).toBe(false);
    expect(neither.cards.some((card) => card.id === serviceCard('x:host:payments.ledger.example'))).toBe(true);
    // A chosen repository without a saved graph adds nothing but its own card.
    expect(outside(systemBoard(withOutside(), '').board).some(([id]) => id!.startsWith('fieldnotes'))).toBe(false);
  });

  it('groups several shared libraries of one repository into one card that opens the group of the repository', () => {
    const system = withOutside();
    system.parts[1]!.board!.cards.push(create(ArchitectureCardSchema, area('a:money', 'Money', 1)));
    system.parts[1]!.board!.links.push(create(ArchitectureLinkSchema, { from: 'a:api', to: 'a:money', basis: ArchitectureBasis.OBSERVED, connections: 2, parts: [{ kind: ArchitectureLinkKind.IMPORT, observed: 2 }] }));
    const { board, ends } = systemBoard(system, '');
    const grouped = board.cards.find((card) => card.id === librariesCard('billing'))!;
    expect([grouped.label, grouped.summary]).toEqual(['Shared libraries · Billing', 'Order rules, Money']);
    expect(ends.get(librariesCard('billing'))).toEqual({ repositoryId: 'billing', card: null });
    expect(board.links.filter((link) => link.from === partCard('billing', 'a:api') && link.to === librariesCard('billing')).map((link) => link.connections)).toEqual([3]);
    expect(arrows(board, partCard('billing', 't:orders'))).toEqual([librariesCard('billing')]);
  });
});

/**
 * The repositories of `withOutside`, whose parts also import packages. The agent of Storefront marked one package as Text
 * messages, and left two utility packages and one named like a well-known payment library unmarked. The agents of Billing
 * and Ledger each marked the same package of their workers as Text messages. `ledgerMark` names Ledger's mark.
 */
function withPackages(ledgerMark = 'Text messages'): ArchitectureSystem {
  const system = withOutside();
  const pkg = (id: string, label: string, service = false) => create(ArchitectureCardSchema, { id: 'x:' + id, kind: ArchitectureItemKind.EXTERNAL, label, detailKind: 'package', service });
  const imports = (from: string, to: string) => create(ArchitectureLinkSchema, { from, to, basis: ArchitectureBasis.OBSERVED, connections: 1, parts: [{ kind: ArchitectureLinkKind.IMPORT, observed: 1 }] });
  const [storefront, billing, ledger] = system.parts as [ArchitectureSystemPart, ArchitectureSystemPart, ArchitectureSystemPart];
  storefront.board!.uses.push(pkg('npm:@acme/sms', 'Text messages', true), pkg('npm:lodash', 'lodash'), pkg('npm:react', 'react'), pkg('npm:stripe', 'stripe'));
  storefront.board!.links.push(...['x:npm:@acme/sms', 'x:npm:lodash', 'x:npm:react', 'x:npm:stripe'].map((to) => imports('a:web', to)));
  billing.board!.uses.push(pkg('go:github.com/acme/sms-go', 'Text messages', true));
  billing.board!.links.push(imports('a:worker', 'x:go:github.com/acme/sms-go'));
  ledger.board!.uses.push(pkg('go:github.com/acme/sms-go', ledgerMark, true));
  ledger.board!.links.push(imports('a:worker', 'x:go:github.com/acme/sms-go'));
  return system;
}

describe('the packages that the agent of a repository marked as outside services', () => {
  const sms = serviceCard('x:go:github.com/acme/sms-go', 'Text messages');
  const arrows = (board: { links: { from: string; to: string }[] }, to: string) => board.links.filter((link) => link.to === to).map((link) => link.from);

  it('draws a marked package as an outside service named with its repository, with an arrow from the part that imports it, and needs no host', () => {
    const { board, services } = systemBoard(withPackages(), '');
    const marked = serviceCard('x:npm:@acme/sms', 'Text messages');
    expect(board.cards.find((card) => card.id === marked)).toMatchObject({ label: 'Text messages · Storefront', kind: ArchitectureItemKind.EXTERNAL });
    expect(arrows(board, marked)).toEqual([partCard('storefront', 'a:web')]);
    expect(services.get(partCard('storefront', 'x:npm:@acme/sms'))).toBe(marked);
  });

  it('leaves out every unmarked package, also one named like a well-known library of a payment service', () => {
    const { board } = systemBoard(withPackages(), '');
    for (const name of ['lodash', 'react', 'stripe', 'preact']) {
      expect(board.cards.some((card) => card.id.includes('x:npm:' + name))).toBe(false);
      expect(board.links.some((link) => link.to.includes('x:npm:' + name))).toBe(false);
    }
  });

  it('joins the marks of two repositories only for the same package with the same name, and keeps apart what only shares the name', () => {
    const { board } = systemBoard(withPackages(), '');
    // The same package with the same mark is one card, called by both workers.
    expect(board.cards.find((card) => card.id === sms)).toMatchObject({ label: 'Text messages · Billing + Ledger', summary: 'Called by Billing, Ledger.' });
    expect(arrows(board, sms)).toEqual([partCard('billing', 'a:worker'), partCard('ledger', 'a:worker')]);
    // Another package with the same name stays its own card.
    expect(board.cards.filter((card) => card.label.startsWith('Text messages · ')).map((card) => card.label)).toEqual(['Text messages · Storefront', 'Text messages · Billing + Ledger']);
    // The same package with another mark stays two cards.
    const apart = systemBoard(withPackages('Text alerts'), '').board;
    expect(apart.cards.find((card) => card.id === sms)).toMatchObject({ label: 'Text messages · Billing' });
    expect(apart.cards.find((card) => card.id === serviceCard('x:go:github.com/acme/sms-go', 'Text alerts'))).toMatchObject({ label: 'Text alerts · Ledger' });
  });
});
