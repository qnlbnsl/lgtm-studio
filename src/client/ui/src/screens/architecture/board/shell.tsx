import { useState } from 'preact/hooks';
import { t } from '../../../texts';
import type { BoardShellProps } from './types';
import '../../../css/architecture-board.css';

/**
 * Places a panel beside the board. On a phone the panel is a sheet at the foot of the board.
 * The sheet starts low, so that the map stays in sight and in reach, and its handle makes it tall.
 */
export function BoardShell({ children, panel }: BoardShellProps) {
  const [tall, setTall] = useState(false);
  return <div class="archb-shell" data-panel={panel ? 'true' : undefined} data-sheet={tall ? 'tall' : 'low'}>
    <div class="archb-shell-board">{children}</div>
    {panel ? <div class="archb-shell-panel">
      <button type="button" class="archb-shell-handle" aria-expanded={tall} aria-label={tall ? t('architecture.board.sheet.less') : t('architecture.board.sheet.more')} onClick={() => setTall(!tall)}><span /></button>
      {panel}
    </div> : null}
  </div>;
}
