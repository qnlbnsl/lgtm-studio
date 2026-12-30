import { resultRoute } from '../../data';
import { go } from '../../lib';
import { t } from '../../texts';
import type { Project } from '../../types';
import { deliverablesReady } from './waits';

/** The button shows only while there is something to review. */
export function ReviewDeliverables({ project }: { project: Project }) {
  if (!deliverablesReady(project)) return null;
  return <button type="button" class="btn primary ic-review" onClick={() => go(resultRoute(project.id))}>{t('import_center.review.button')}</button>;
}
