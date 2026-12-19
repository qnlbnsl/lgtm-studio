// The person's place on the Architecture page, kept in the address.
//
// The router accepts no address below `design/architecture`, so the place lives in the query string. A reload, a new
// graph and an answer of the agent all read the same address, and so the person stays where they were.
// Every part of the place has one short key. A key that is absent means the plain state: the system view, no
// selection, no panel.

/** The lists that open as a panel beside the board. */
export const LISTS = ['flows', 'screens', 'entries', 'changes', 'findings', 'coverage', 'history', 'corrections'] as const;
export type ListName = typeof LISTS[number];

/** The panel beside the board that shows the whole text of the drawn answer. It takes the place of a list. */
export const WHOLE_ANSWER = 'answer';
export type PanelName = ListName | typeof WHOLE_ANSWER;

/** The flow identifier that stands for a path traced between two chosen items. */
export const TRACED = 'trace';

export interface Place {
  /** The earlier graph that the person reads. Empty for the newest. */
  graph: string;
  /** The item whose inside the board shows. Empty for the system view. */
  focus: string;
  /** The page of cards, from zero. */
  page: number;
  /** The item of the details panel. */
  item: string;
  /** The two ends of the open link. */
  from: string;
  to: string;
  /** The open panel beside the board: a list, or the whole answer. */
  list: PanelName | '';
  /** The stop of the guided tour, from zero. Minus one when the tour is closed. */
  tour: number;
  /** The playing flow, and its step from zero. */
  flow: string;
  step: number;
  /** The two ends of a traced path. */
  traceFrom: string;
  traceTo: string;
  /** The answer of the agent that is drawn on the board. */
  answer: string;
  /** The health finding whose items are marked on the board. */
  finding: string;
  /** True when the board holds only the items of the playing flow or answer, as one focused board. */
  one: boolean;
  /** True when the dedicated conversation is open beside the board. */
  chat: boolean;
  /** The kinds of connection and the statuses that the board leaves out. */
  hiddenKinds: number[];
  hiddenStatuses: number[];
  /** The place before a tour, a flow or an answer moved the board, as a query string. */
  was: string;
  /** True when the board holds the changed files of the recent work together, as one focused board. */
  recent: boolean;
  /** False when the board leaves out the marks of recent changes and their notes. */
  highlights: boolean;
}

export const HOME: Readonly<Place> = Object.freeze({
  graph: '', focus: '', page: 0, item: '', from: '', to: '', list: '', tour: -1, flow: '', step: 0,
  traceFrom: '', traceTo: '', answer: '', finding: '', one: false, chat: false, hiddenKinds: [], hiddenStatuses: [], was: '',
  recent: false, highlights: true,
});

/** The keys of the address that belong to the place. Every other key is kept as it is. */
const KEYS = ['graph', 'at', 'pg', 'item', 'from', 'to', 'list', 'tour', 'flow', 'step', 'tf', 'tt', 'answer', 'finding', 'one', 'ask', 'hk', 'hs', 'was', 'rw', 'hc'] as const;

const count = (text: string | null): number => {
  const n = Number(text);
  return Number.isInteger(n) && n > 0 ? n : 0;
};
const numbers = (text: string | null): number[] =>
  [...new Set((text ?? '').split('.').map(Number).filter((n) => Number.isInteger(n) && n > 0))].sort((a, b) => a - b);

/** Reads the place from the query string of the address. */
export function readPlace(query: URLSearchParams): Place {
  const list = query.get('list') ?? '';
  const flow = query.get('flow') ?? '';
  const answer = query.get('answer') ?? '';
  const finding = flow || answer ? '' : query.get('finding') ?? '';
  return {
    graph: query.get('graph') ?? '',
    focus: query.get('at') ?? '',
    page: count(query.get('pg')),
    item: query.get('item') ?? '',
    from: query.get('from') ?? '',
    to: query.get('to') ?? '',
    list: list === WHOLE_ANSWER || (LISTS as readonly string[]).includes(list) ? list as PanelName : '',
    // The address counts stops and steps from one, as the page shows them.
    tour: query.has('tour') ? Math.max(0, count(query.get('tour')) - 1) : -1,
    flow,
    step: flow || answer || finding ? Math.max(0, count(query.get('step')) - 1) : 0,
    traceFrom: query.get('tf') ?? '',
    traceTo: query.get('tt') ?? '',
    answer,
    finding,
    one: !!(flow || answer) && query.get('one') === '1',
    chat: query.get('ask') === '1',
    hiddenKinds: numbers(query.get('hk')),
    hiddenStatuses: numbers(query.get('hs')),
    was: query.get('was') ?? '',
    recent: !flow && !answer && !finding && !query.has('tour') && query.get('rw') === '1',
    highlights: query.get('hc') !== '0',
  };
}

/** Writes the place into a copy of the query string, and keeps every key that is not part of the place. */
export function writePlace(query: URLSearchParams, place: Place): URLSearchParams {
  const next = new URLSearchParams(query);
  for (const key of KEYS) next.delete(key);
  const put = (key: typeof KEYS[number], value: string) => { if (value) next.set(key, value); };
  put('graph', place.graph);
  put('at', place.focus);
  put('pg', place.page > 0 ? String(place.page) : '');
  put('item', place.item);
  if (place.from && place.to) { put('from', place.from); put('to', place.to); }
  put('list', place.list);
  put('tour', place.tour >= 0 ? String(place.tour + 1) : '');
  put('flow', place.flow);
  put('answer', place.answer);
  put('finding', place.finding);
  put('step', (place.flow || place.answer || place.finding) && place.step > 0 ? String(place.step + 1) : '');
  put('one', (place.flow || place.answer) && place.one ? '1' : '');
  if (place.traceFrom || place.traceTo) { put('tf', place.traceFrom); put('tt', place.traceTo); }
  put('ask', place.chat ? '1' : '');
  put('hk', place.hiddenKinds.join('.'));
  put('hs', place.hiddenStatuses.join('.'));
  put('was', place.was);
  put('rw', place.recent ? '1' : '');
  put('hc', place.highlights ? '' : '0');
  return next;
}

/** The address of a place: the path of the page and its query string. */
export function placeAddress(path: string, query: URLSearchParams, place: Place): string {
  const next = writePlace(query, place);
  return next.size ? `${path}?${next}` : path;
}

/** True when a tour, a flow or an answer leads the board. */
export const guided = (place: Place): boolean => place.tour >= 0 || !!place.flow || !!place.answer || !!place.finding;

/** The part of a place that says where the board stands, as the text that `was` keeps. */
export function remembered(place: Place): string {
  const spot = { ...HOME, focus: place.focus, page: place.page, item: place.item, from: place.from, to: place.to };
  // A place at the system view still needs a text, so that the page knows that there is a place to return to.
  return writePlace(new URLSearchParams(), spot).toString() || 'at=';
}

/** The whole answer closes with its answer. A list stays open. */
const withoutAnswer = (list: PanelName | ''): ListName | '' => (list === WHOLE_ANSWER ? '' : list);

/** Starts a tour, a flow or an answer from a place. It keeps the place to return to, unless one is already kept. */
export function lead(place: Place, change: Partial<Place>): Place {
  return {
    ...place, tour: -1, flow: '', step: 0, answer: '', finding: '', one: false, recent: false, traceFrom: '', traceTo: '', list: withoutAnswer(place.list),
    was: place.was || remembered(place), ...change,
  };
}

/** Ends the tour, the flow or the answer. The board stays where it is. */
export function settle(place: Place): Place {
  return { ...place, tour: -1, flow: '', step: 0, answer: '', finding: '', one: false, recent: false, traceFrom: '', traceTo: '', list: withoutAnswer(place.list), was: '' };
}

/** Ends the tour, the flow or the answer, and returns the board to the place that `was` keeps. */
export function goBack(place: Place): Place {
  const spot = readPlace(new URLSearchParams(place.was));
  return { ...settle(place), focus: spot.focus, page: spot.page, item: spot.item, from: spot.from, to: spot.to };
}

/** Moves the board to another item. The selection and the page belong to the board that the person leaves. */
export function moveTo(place: Place, focus: string, item = ''): Place {
  return { ...place, focus, page: 0, item, from: '', to: '' };
}
