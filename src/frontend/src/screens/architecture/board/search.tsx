import type { SearchBoxProps } from './types';

/** The search field of the map. This is a stub that compiles while the box is built. */
export function SearchBox(props: SearchBoxProps) {
  return <div class="archb-search" data-archb-stub aria-busy={props.busy ? 'true' : undefined} />;
}
