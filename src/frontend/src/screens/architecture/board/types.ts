// The props of the Architecture board components.
//
// Every component in this folder is driven only by props and callbacks.
// A component fetches nothing and holds no state of the server.
// The page around them owns the data, the jobs, the conversation, the tour and the flows.
// This file is the seam between the two, decided on 2026-12-15.
import type { ComponentChildren } from 'preact';
import type {
  ArchitectureBoard, ArchitectureCard, ArchitectureCorrectionKind, ArchitectureHit, ArchitectureItem,
  ArchitectureLinkKind, ArchitectureReviewFinding, ArchitectureScreen, ArchitectureStatus, GetArchitectureConnectionResponse,
} from '@lgtm/api/architecture';
import type { BoardPoint } from './canvas';

/**
 * Why a card is highlighted.
 * `answer` marks a card that an answer of the conversation names.
 * `step` marks a step of a flow or a stop of the tour, and `current` marks the step that is shown now.
 * `hit` marks a result of a search.
 */
export type BoardMarkTone = 'answer' | 'step' | 'current' | 'hit';

/** One highlight of a card. `order` is the number of a step, from 1. `note` is one sentence that the card shows as a tooltip. */
export interface BoardMark {
  tone: BoardMarkTone; order?: number; note?: string;
  /** The other steps that the card holds, in order, when several steps of a path lie inside one card. */
  also?: number[];
}

/** The two ends of one arrow of a board. */
export interface BoardLinkRef { from: string; to: string }

/** The key of an arrow inside `markedLinks`. */
export const linkKey = (from: string, to: string): string => from + '→' + to;

export interface BoardViewProps {
  /** The board to draw. Null draws the loading state while `busy` is true, and the empty state otherwise. */
  board: ArchitectureBoard | null;
  /** The card whose details are open. The view scrolls it into sight when it changes. */
  selected: string | null;
  /** The arrow whose evidence is open. It is drawn as selected. */
  selectedLink?: BoardLinkRef | null;
  /** The cards to highlight for an answer, a flow, the tour or a search. */
  marks?: ReadonlyMap<string, BoardMark>;
  /**
   * The arrows to highlight, as keys made by `linkKey`.
   * Without it, an arrow is highlighted when both of its cards are marked.
   */
  markedLinks?: ReadonlySet<string>;
  /** The number of findings of a current design review on each planned card of a blueprint, by card identifier. */
  reviewed?: ReadonlyMap<string, number>;
  /** True to draw every card and arrow without a mark quietly. It has no effect when nothing is marked. */
  dimUnmarked?: boolean;
  /** False to leave out the marks of recent changes and their notes. True by default. */
  highlights?: boolean;
  /** True to show the note of a change in place of a card's summary, as the Recent work board does. */
  changeNotes?: boolean;
  /** True while the page loads a board. A board that is already drawn stays readable. */
  busy?: boolean;
  /** Controls of the page, drawn as a rail of icons along the left edge of the canvas, or a row under the path on a phone. */
  toolbar?: ComponentChildren;
  /** What the page adds to the path at the top left of the canvas, such as the state of the analysis. */
  head?: ComponentChildren;
  /** A card at the bottom left of the canvas, such as the current stop of a tour. */
  dock?: ComponentChildren;
  /** What the empty state says instead of its own sentence, for example after a filter hid every card. */
  empty?: ComponentChildren;
  /**
   * A single click on a card, or Space on it, asks for its details.
   * Enter does the same on a card that cannot be opened.
   * Escape, Backspace and a click on the background ask to close the details with null.
   */
  onSelect(id: string | null): void;
  /** A double click, Enter on a card with children, or the open button of a card asks to drill in. */
  onOpen(id: string): void;
  /** The up button, or Escape or Backspace while nothing is selected, asks for the parent board. */
  onUp(): void;
  /** A click on an arrow, or Enter on it, asks for the evidence of that arrow. */
  onLink(from: string, to: string): void;
  /** The pager asks for another page of cards, from zero. */
  onPage(page: number): void;
  /** A breadcrumb asks for the board of that item. */
  onCrumb(id: string): void;
  /**
   * The context menu asks to name items in the question: a card, both ends of an arrow, or none for the open board.
   * Without it the menus offer no question.
   */
  onAsk?(itemIds: string[]): void;
  /** The context menu of a card with a path asks to open its source. */
  onOpenSource?(path: string, line: number): void;
  /** A place to open the board at instead of fitting it, such as a place that the address kept. */
  view?: BoardPoint | null;
  /** The place of the board after the person moved or zoomed it, or null while the board is fitted. */
  onView?(view: BoardPoint | null): void;
}

/**
 * A correction as the forms of the item panel write it.
 * The member names are those of the generated `ArchitectureCorrection`, so the page can pass a draft to `create()` unchanged.
 * `id` is set only when the draft replaces a saved correction.
 */
export interface CorrectionDraft {
  id?: string;
  kind: ArchitectureCorrectionKind;
  itemId: string;
  toItemId?: string;
  text?: string;
  status?: ArchitectureStatus;
  linkKind?: ArchitectureLinkKind;
  /** The flow, the position of the step or stop, and the title of a stop, for an edit of a flow or of the tour. */
  flowId?: string;
  step?: number;
  title?: string;
}

/** A flow that the item panel can name. The item itself carries only the identifiers. */
export interface FlowName { id: string; title: string }

export interface ItemPanelProps {
  /** The item to show. Null shows the loading state while `loading` is true, and nothing to read otherwise. */
  item: ArchitectureItem | null;
  loading: boolean;
  /** The titles of the flows of the graph. Without it the panel shows the identifier of a flow. */
  flows?: readonly FlowName[];
  /** The screens that the item shows up behind, as Floorplan's "Shown on these screens". */
  screens?: readonly ArchitectureScreen[];
  /** Open the board of everything behind a screen. */
  onScreen?(screen: ArchitectureScreen): void;
  /**
   * The cards that a person can choose as the other end of a traced path, a move or a new link.
   * The panel filters them by the typed text. The page can answer `onTargetQuery` with search results here.
   */
  targets?: readonly ArchitectureCard[];
  /** The person typed in a target field. The page may search and pass the results back in `targets`. */
  onTargetQuery?(text: string): void;
  /** True while the page saves or removes a correction. The forms are disabled meanwhile. */
  saving?: boolean;
  /** One sentence on why the last correction was not saved. */
  error?: string | null;
  /** Show another item: a neighbour, a breadcrumb, an endpoint or a symbol. */
  onNavigate(id: string): void;
  /** Open a file of the checkout at a line. The line is zero for the whole file. */
  onOpenSource(path: string, line: number): void;
  /** Ask the Architecture conversation about this item. */
  onAsk(id: string): void;
  /** Trace a path of connections from one item to another. */
  onTrace(from: string, to: string): void;
  /** Save a correction: rename, describe, move, set the status, add a note, add a link or hide a link. */
  onCorrect(draft: CorrectionDraft): void;
  onRemoveCorrection(id: string): void;
  /** Show a flow that passes through the item. Without it the flows are listed and cannot be opened. */
  onFlow?(id: string): void;
  /**
   * Copy the build request of a planned part. It resolves true when the text reached the clipboard.
   * The request is only text: it starts no task and no team.
   */
  onBuild?(item: ArchitectureItem): Promise<boolean>;
  /** The findings of a current design review about the item, for a planned part of a blueprint. */
  review?: readonly ArchitectureReviewFinding[];
  onClose(): void;
}

export interface ConnectionPanelProps {
  /** One page of the connections that an arrow gathers. Null shows the loading state while `loading` is true. */
  connection: GetArchitectureConnectionResponse | null;
  loading: boolean;
  /** The page that `connection` holds, from zero. */
  page?: number;
  /** How many connections one page holds. The contract says 50. */
  pageSize?: number;
  /** True while the page saves the correction that hides the arrow. */
  saving?: boolean;
  onOpenSource(path: string, line: number): void;
  onNavigate(id: string): void;
  /** Hide every connection from one card to another, as a correction. A blueprint takes no correction, so it leaves this out. */
  onHide?(from: string, to: string): void;
  /** Names both ends of the arrow in the question. */
  onAsk?(itemIds: string[]): void;
  onPage(page: number): void;
  onClose(): void;
}

export interface SearchBoxProps {
  /** The results of the last query. */
  hits: readonly ArchitectureHit[];
  /** How many items matched in all. The box says so when it is more than the hits. */
  total?: number;
  /** True while the page searches. */
  busy: boolean;
  /**
   * The person typed. The box waits for `delay` milliseconds of silence first, 150 by default.
   * An empty text is reported at once, and asks the page to clear the hits.
   */
  onQuery(text: string): void;
  onPick(hit: ArchitectureHit): void;
  delay?: number;
  /** False to leave the `/` key alone. By default `/` moves the focus into the box from anywhere outside a text field. */
  hotkey?: boolean;
  /** True for a button in a rail of tools. The field opens beside the button, and closes when it loses the focus empty. */
  compact?: boolean;
}

export interface FilterMenuProps {
  /** The kinds of connection that the board leaves out. */
  hiddenKinds: readonly ArchitectureLinkKind[];
  /** The statuses that the board leaves out, such as tests and generated files. */
  hiddenStatuses: readonly ArchitectureStatus[];
  onHiddenKinds(next: ArchitectureLinkKind[]): void;
  onHiddenStatuses(next: ArchitectureStatus[]): void;
  /** True when the board names connections in developer terms and shows paths on cards. */
  technical?: boolean;
  /** Without it the menu offers no switch for technical detail. */
  onTechnical?(on: boolean): void;
}

export interface BoardShellProps {
  /** The board view. */
  children: ComponentChildren;
  /** An item panel or a connection panel. Null gives the whole width to the board. */
  panel?: ComponentChildren;
}
