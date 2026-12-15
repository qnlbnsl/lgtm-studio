import type { FilterMenuProps } from './types';

/** The menu that hides kinds of connection and statuses. This is a stub that compiles while the menu is built. */
export function FilterMenu(props: FilterMenuProps) {
  return <div class="archb-filter" data-archb-stub data-hidden={props.hiddenKinds.length + props.hiddenStatuses.length} />;
}
