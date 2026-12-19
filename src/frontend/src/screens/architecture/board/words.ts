// The words and the icons that the Architecture board uses for the values of the contract.
import {
  ArchitectureAreaKind as Area, ArchitectureBasis as Basis, ArchitectureCorrectionKind as Fix, ArchitectureItemKind as Kind,
  ArchitectureLinkKind as LinkKind, ArchitectureReviewFindingKind as Finding, ArchitectureStatus as Status,
  type ArchitectureCard, type ArchitectureLinkPart,
} from '@lgtm/api/architecture';
import { t, type TextKey } from '../../../texts';

const KIND = {
  [Kind.UNSPECIFIED]: 'architecture.board.kind.item', [Kind.SYSTEM]: 'architecture.board.kind.system', [Kind.AREA]: 'architecture.board.kind.area',
  [Kind.FOLDER]: 'architecture.board.kind.folder', [Kind.FILE]: 'architecture.board.kind.file', [Kind.SYMBOL]: 'architecture.board.kind.symbol',
  [Kind.ENDPOINT]: 'architecture.board.kind.endpoint', [Kind.STORE]: 'architecture.board.kind.store', [Kind.EXTERNAL]: 'architecture.board.kind.external',
} as const satisfies Record<Kind, TextKey>;
const KIND_ICON: Record<Kind, string> = {
  [Kind.UNSPECIFIED]: 'square', [Kind.SYSTEM]: 'network', [Kind.AREA]: 'layers', [Kind.FOLDER]: 'folder', [Kind.FILE]: 'file-code',
  [Kind.SYMBOL]: 'hash', [Kind.ENDPOINT]: 'route', [Kind.STORE]: 'database', [Kind.EXTERNAL]: 'plug',
};
const AREA = {
  [Area.UNSPECIFIED]: 'architecture.board.kind.area', [Area.INTERFACE]: 'architecture.board.area.interface', [Area.SERVICE]: 'architecture.board.area.service',
  [Area.WORKER]: 'architecture.board.area.worker', [Area.LIBRARY]: 'architecture.board.area.library', [Area.FEATURE]: 'architecture.board.area.feature',
  [Area.DATA]: 'architecture.board.area.data', [Area.CONTRACT]: 'architecture.board.area.contract', [Area.CONFIGURATION]: 'architecture.board.area.configuration',
  [Area.TEST]: 'architecture.board.area.test', [Area.TOOLING]: 'architecture.board.area.tooling', [Area.INFRASTRUCTURE]: 'architecture.board.area.infrastructure',
  [Area.DOCUMENTATION]: 'architecture.board.area.documentation',
} as const satisfies Record<Area, TextKey>;
const AREA_ICON: Record<Area, string> = {
  [Area.UNSPECIFIED]: 'layers', [Area.INTERFACE]: 'monitor', [Area.SERVICE]: 'server', [Area.WORKER]: 'cpu', [Area.LIBRARY]: 'package',
  [Area.FEATURE]: 'component', [Area.DATA]: 'database', [Area.CONTRACT]: 'workflow', [Area.CONFIGURATION]: 'sliders-horizontal',
  [Area.TEST]: 'test-tube-diagonal', [Area.TOOLING]: 'wrench', [Area.INFRASTRUCTURE]: 'hard-drive', [Area.DOCUMENTATION]: 'book-open',
};
const STATUS = {
  [Status.UNSPECIFIED]: 'architecture.board.status.unknown', [Status.SHIPPED]: 'architecture.board.status.shipped', [Status.TEST]: 'architecture.board.status.test',
  [Status.GENERATED]: 'architecture.board.status.generated', [Status.VENDORED]: 'architecture.board.status.vendored', [Status.LEGACY]: 'architecture.board.status.legacy',
  [Status.EXPERIMENT]: 'architecture.board.status.experiment', [Status.DOCUMENTATION]: 'architecture.board.status.documentation', [Status.TOOLING]: 'architecture.board.status.tooling',
} as const satisfies Record<Status, TextKey>;
const LINK = {
  [LinkKind.UNSPECIFIED]: 'architecture.board.link.other', [LinkKind.IMPORT]: 'architecture.board.link.import', [LinkKind.CALL]: 'architecture.board.link.call',
  [LinkKind.HTTP]: 'architecture.board.link.http', [LinkKind.RPC]: 'architecture.board.link.rpc', [LinkKind.MESSAGE]: 'architecture.board.link.message',
  [LinkKind.STORE_READ]: 'architecture.board.link.store_read', [LinkKind.STORE_WRITE]: 'architecture.board.link.store_write', [LinkKind.QUEUE]: 'architecture.board.link.queue',
  [LinkKind.EXTERNAL]: 'architecture.board.link.external', [LinkKind.OTHER]: 'architecture.board.link.other',
} as const satisfies Record<LinkKind, TextKey>;
const LINK_TECH = {
  [LinkKind.UNSPECIFIED]: 'architecture.board.link_tech.other', [LinkKind.IMPORT]: 'architecture.board.link_tech.import', [LinkKind.CALL]: 'architecture.board.link_tech.call',
  [LinkKind.HTTP]: 'architecture.board.link_tech.http', [LinkKind.RPC]: 'architecture.board.link_tech.rpc', [LinkKind.MESSAGE]: 'architecture.board.link_tech.message',
  [LinkKind.STORE_READ]: 'architecture.board.link_tech.store_read', [LinkKind.STORE_WRITE]: 'architecture.board.link_tech.store_write', [LinkKind.QUEUE]: 'architecture.board.link_tech.queue',
  [LinkKind.EXTERNAL]: 'architecture.board.link_tech.external', [LinkKind.OTHER]: 'architecture.board.link_tech.other',
} as const satisfies Record<LinkKind, TextKey>;
const LINK_WHY = {
  [LinkKind.UNSPECIFIED]: 'architecture.board.link_why.other', [LinkKind.IMPORT]: 'architecture.board.link_why.import', [LinkKind.CALL]: 'architecture.board.link_why.call',
  [LinkKind.HTTP]: 'architecture.board.link_why.http', [LinkKind.RPC]: 'architecture.board.link_why.rpc', [LinkKind.MESSAGE]: 'architecture.board.link_why.message',
  [LinkKind.STORE_READ]: 'architecture.board.link_why.store_read', [LinkKind.STORE_WRITE]: 'architecture.board.link_why.store_write', [LinkKind.QUEUE]: 'architecture.board.link_why.queue',
  [LinkKind.EXTERNAL]: 'architecture.board.link_why.external', [LinkKind.OTHER]: 'architecture.board.link_why.other',
} as const satisfies Record<LinkKind, TextKey>;

// The board is written for everyone. A person may switch on technical detail, which names connections in developer terms and
// shows paths on cards. The page sets the choice before it draws, as the language of the texts is set.
let technical = false;
export const setTechnicalWords = (on: boolean): void => { technical = on; };
export const technicalWords = (): boolean => technical;

const BASIS = {
  [Basis.UNSPECIFIED]: 'architecture.board.basis.unknown', [Basis.OBSERVED]: 'architecture.board.basis.observed',
  [Basis.INFERRED]: 'architecture.board.basis.inferred', [Basis.MIXED]: 'architecture.board.basis.mixed',
} as const satisfies Record<Basis, TextKey>;
const FIX = {
  [Fix.UNSPECIFIED]: 'architecture.board.fix.other', [Fix.RENAME]: 'architecture.board.fix.rename', [Fix.DESCRIBE]: 'architecture.board.fix.describe',
  [Fix.MOVE]: 'architecture.board.fix.move', [Fix.STATUS]: 'architecture.board.fix.status', [Fix.ADD_LINK]: 'architecture.board.fix.add_link',
  [Fix.HIDE_LINK]: 'architecture.board.fix.hide_link', [Fix.NOTE]: 'architecture.board.fix.note', [Fix.DISMISS]: 'architecture.board.fix.dismiss',
  [Fix.SAVE_FLOW]: 'architecture.board.fix.save_flow', [Fix.EDIT_FLOW_STEP]: 'architecture.board.fix.edit_flow_step', [Fix.EDIT_TOUR_STOP]: 'architecture.board.fix.edit_tour_stop',
} as const satisfies Record<Fix, TextKey>;

/** Every kind of connection that a person can hide, in the order of the contract. */
export const LINK_KINDS: readonly LinkKind[] = [
  LinkKind.IMPORT, LinkKind.CALL, LinkKind.HTTP, LinkKind.RPC, LinkKind.MESSAGE, LinkKind.STORE_READ, LinkKind.STORE_WRITE, LinkKind.QUEUE, LinkKind.EXTERNAL, LinkKind.OTHER,
];
/** Every status that a person can hide or set, in the order of the contract. */
export const STATUSES: readonly Status[] = [
  Status.SHIPPED, Status.TEST, Status.GENERATED, Status.VENDORED, Status.LEGACY, Status.EXPERIMENT, Status.DOCUMENTATION, Status.TOOLING,
];
/** The corrections that the forms of the item panel offer, in the order of the contract. */
export const FIXES: readonly Fix[] = [Fix.RENAME, Fix.DESCRIBE, Fix.MOVE, Fix.STATUS, Fix.NOTE, Fix.ADD_LINK, Fix.HIDE_LINK];

/** The mark between the parts of a list. It is punctuation, so it is not in the catalog of texts. */
const SEPARATOR = ', ';

const known = <T extends number>(table: Record<number, unknown>, value: T, fallback: T): T => (value in table ? value : fallback);

export const kindName = (kind: Kind): string => t(KIND[known(KIND, kind, Kind.UNSPECIFIED)]);
export const areaName = (area: Area): string => t(AREA[known(AREA, area, Area.UNSPECIFIED)]);
export const statusName = (status: Status): string => t(STATUS[known(STATUS, status, Status.UNSPECIFIED)]);
export const linkKindName = (kind: LinkKind): string => t((technical ? LINK_TECH : LINK)[known(LINK, kind, LinkKind.OTHER)]);
/** What a kind of connection means, in plain words. */
export const linkKindExplanation = (kind: LinkKind): string => t(LINK_WHY[known(LINK_WHY, kind, LinkKind.OTHER)]);
export const basisName = (basis: Basis): string => t(BASIS[known(BASIS, basis, Basis.UNSPECIFIED)]);
export const fixName = (fix: Fix): string => t(FIX[known(FIX, fix, Fix.UNSPECIFIED)]);

/** The icon of a card: the role of an area, or the kind of any other item. */
export function cardIcon(card: Pick<ArchitectureCard, 'kind' | 'areaKind'>): string {
  if (card.kind === Kind.AREA && card.areaKind !== Area.UNSPECIFIED) return AREA_ICON[card.areaKind] ?? 'layers';
  return KIND_ICON[card.kind] ?? 'square';
}

/** The kind of a card in words: the role of an area, the kind of a symbol or a store, or the kind of the item. */
export function cardKind(card: Pick<ArchitectureCard, 'kind' | 'areaKind' | 'detailKind'>): string {
  if (card.kind === Kind.AREA && card.areaKind !== Area.UNSPECIFIED) return areaName(card.areaKind);
  if ((card.kind === Kind.SYMBOL || card.kind === Kind.STORE) && card.detailKind) return t('architecture.board.kind.detailed', { kind: kindName(card.kind), detail: card.detailKind });
  return kindName(card.kind);
}

/** The name that a card shows: the method and the address of an endpoint, or the label. */
export function cardTitle(card: Pick<ArchitectureCard, 'kind' | 'label' | 'method' | 'address' | 'id'>): string {
  if (card.kind === Kind.ENDPOINT && card.address) return (card.method ? card.method + ' ' : '') + card.address;
  return card.label || card.id;
}

/** True for a status that a card names with a badge. Shipped code carries no badge. */
export const badged = (status: Status): boolean => status !== Status.UNSPECIFIED && status !== Status.SHIPPED;

/** The kinds inside one arrow as words with their numbers, such as "Imports 8, Calls 4". */
export function partsText(parts: readonly ArchitectureLinkPart[]): string {
  return parts.filter((p) => p.observed + p.inferred > 0)
    .map((p) => t('architecture.board.link.part', { kind: linkKindName(p.kind), count: p.observed + p.inferred }))
    .join(SEPARATOR);
}

/** Joins the parts of an accessible name. */
export const sentence = (parts: (string | false | null | undefined)[]): string => parts.filter(Boolean).join(SEPARATOR);

/** A path with a line, such as `src/main.go:12`. */
export const sourceText = (path: string, line: number, endLine = 0): string => (line ? path + ':' + line + (endLine > line ? '-' + endLine : '') : path);

const FINDING = {
  [Finding.UNSPECIFIED]: 'architecture.review.kind.other', [Finding.MISSING_PART]: 'architecture.review.kind.missing_part',
  [Finding.UNCLEAR_RESPONSIBILITY]: 'architecture.review.kind.unclear_responsibility', [Finding.RISKY_DEPENDENCY]: 'architecture.review.kind.risky_dependency',
  [Finding.SPECIFICATION_GAP]: 'architecture.review.kind.specification_gap', [Finding.OPEN_QUESTION]: 'architecture.review.kind.open_question',
} as const satisfies Record<Finding, TextKey>;

/** The name of the kind of a finding of a design review. */
export function findingKindName(kind: Finding): string {
  return t(FINDING[kind] ?? FINDING[Finding.UNSPECIFIED]);
}
