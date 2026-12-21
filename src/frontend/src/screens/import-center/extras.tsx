// The Extras step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
import type { StepProps } from './index';
import { t } from '../../texts';
import '../../css/import-extras.css';

export function ExtrasStep({ s: _s, project: _project, next: _next }: StepProps) {
  return <section class="ic-extras" aria-label={t('import_center.extras.title')}>
    <h2>{t('import_center.extras.title')}</h2>
  </section>;
}
