import type { ConnectionPanelProps } from './types';

/** The evidence of one arrow. This is a stub that compiles while the panel is built. */
export function ConnectionPanel(props: ConnectionPanelProps) {
  return <aside class="archb-panel" data-archb-stub aria-busy={props.loading ? 'true' : undefined} />;
}
