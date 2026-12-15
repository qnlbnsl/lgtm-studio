import type { BoardViewProps } from './types';

/** The arranged canvas of one board. This is a stub that compiles while the view is built. */
export function BoardView(props: BoardViewProps) {
  return <section class="archb" data-archb-stub aria-busy={props.busy ? 'true' : undefined}>{props.toolbar}</section>;
}
