import type { ItemPanelProps } from './types';

/** The details of one item. This is a stub that compiles while the panel is built. */
export function ItemPanel(props: ItemPanelProps) {
  return <aside class="archb-panel" data-archb-stub aria-busy={props.loading ? 'true' : undefined} />;
}
