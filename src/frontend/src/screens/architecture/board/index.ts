// The Architecture board: the drawing and reading components of the Architecture tab.
// The props of every component are in ./types.
export { BoardView } from './view';
export { ItemPanel } from './item-panel';
export { ConnectionPanel } from './connection-panel';
export { SearchBox } from './search';
export { FilterMenu } from './filters';
export { BoardShell } from './shell';
export { linkKey } from './types';
export type { BoardPoint } from './canvas';
export type {
  BoardLinkRef, BoardMark, BoardMarkTone, BoardShellProps, BoardViewProps, ConnectionPanelProps, CorrectionDraft,
  FilterMenuProps, FlowName, ItemPanelProps, SearchBoxProps,
} from './types';
