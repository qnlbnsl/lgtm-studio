import type { BoardShellProps } from './types';

/** Places a panel beside the board, or over it as a sheet on a phone. */
export function BoardShell({ children, panel }: BoardShellProps) {
  return <div class="archb-shell" data-panel={panel ? 'true' : undefined}>
    <div class="archb-shell-board">{children}</div>
    {panel ? <div class="archb-shell-panel">{panel}</div> : null}
  </div>;
}
