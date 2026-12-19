import { describe, expect, it } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAreaKind, ArchitectureBasis, ArchitectureHitSchema, ArchitectureItemKind, ArchitectureLinkKind, ArchitectureSystemSchema, type ArchitectureSystem,
} from '@lgtm/api/architecture';
import { boardAddress, combinedAddress, combinedOf, withAddress } from '../src/screens/architecture/system';
import { MAX_COMBINED_HITS, mergeHits, OVERVIEW, partCard, repositoryCard, systemBoard, systemConnection } from '../src/screens/architecture/system-board';

const area = (id: string, label: string, files = 3) => ({ id, kind: ArchitectureItemKind.AREA, label, areaKind: ArchitectureAreaKind.SERVICE, files, children: 2 });

/** A shop whose website and server call a notices service, a notices service with the same card names, and a repository without a graph. */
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
  it('draws one card for each repository and one inferred arrow between two repositories, with every kind of call it gathers', () => {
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
