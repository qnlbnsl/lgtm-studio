// The Discover step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
import type { StepProps } from './index';
import { t } from '../../texts';
import '../../css/import-discover.css';

export function DiscoverStep({ s: _s, project: _project, next: _next }: StepProps) {
  return <section class="ic-discover" aria-label={t('import_center.discover.title')}>
    <h2>{t('import_center.discover.title')}</h2>
  </section>;
}
