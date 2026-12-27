import { useId } from 'preact/hooks';
import { resultRoute } from '../../data';
import { go } from '../../lib';
import { t } from '../../texts';
import type { Project } from '../../types';
import { deliverablesReady } from './waits';

/** Keep the disabled button in the tab order so its explanation is available on focus. */
export function ReviewDeliverables({ project, scanning = false }: { project: Project; scanning?: boolean }) {
  const id = useId();
  const ready = deliverablesReady(project);
  return <span class="ic-review">
    <button type="button" class={ready ? 'btn primary' : 'btn'} aria-disabled={!ready || undefined}
      aria-describedby={ready ? undefined : id} onClick={ready ? () => go(resultRoute(project.id)) : undefined}>
      {t('import_center.review.button')}
    </button>
    {!ready && <span id={id} role="tooltip">{t(scanning ? 'import_center.review.scanning' : 'import_center.review.waiting')}</span>}
  </span>;
}
