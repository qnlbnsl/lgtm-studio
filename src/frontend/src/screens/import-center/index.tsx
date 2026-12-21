// The Import center: the Command center tab of an import project.
//
// The owner decided on 2026-12-20 that an import project's Command center tab is replaced by this wizard.
// The steps are Discover, Products, Extras and Import. Each step lives in its own file in this folder,
// with its own stylesheet and its own block of texts, so the steps can be built side by side.
// The design is docs/specs/2026-12-20-import-wizard/ (plan.md, brief.md and mockups/).
import { useState } from 'preact/hooks';
import type { Project, State } from '../../types';
import { t } from '../../texts';
import { DiscoverStep } from './discover';
import { ProductsStep } from './products';
import { ExtrasStep } from './extras';
import { ProgressStep } from './progress';
import '../../css/import-center.css';

export type StepId = 'discover' | 'products' | 'extras' | 'import';
export const STEPS: StepId[] = ['discover', 'products', 'extras', 'import'];
const STEP_NAMES = { discover: 'import_center.step.discover', products: 'import_center.step.products', extras: 'import_center.step.extras', import: 'import_center.step.import' } as const;

/** What every step receives. */
export interface StepProps { s: State; project: Project; next: () => void }

/** Whether a project is the repository's import project. */
export function isImportProject(project: Project): boolean {
  return !!project.importRequestId;
}

/** The step the import has reached. */
export function reachedStep(_s: State, _project: Project): StepId {
  return 'discover';
}

export function ImportCenter({ s, project }: { s: State; project: Project }) {
  const reached = reachedStep(s, project);
  const [shown, show] = useState<StepId>(reached);
  const next = () => show(STEPS[Math.min(STEPS.indexOf(shown) + 1, STEPS.length - 1)]!);
  const props: StepProps = { s, project, next };
  return <div class="page ic" data-main>
    <ol class="ic-steps" aria-label={t('import_center.steps')}>
      {STEPS.map((id, i) => <li key={id} class={id === shown ? 'on' : STEPS.indexOf(reached) > i ? 'done' : ''}>
        <button type="button" disabled={STEPS.indexOf(reached) < i} aria-current={id === shown ? 'step' : undefined} onClick={() => show(id)}>
          <span class="ic-step-n">{i + 1}</span>{t(STEP_NAMES[id])}
        </button>
      </li>)}
    </ol>
    <div class="ic-body">
      {shown === 'discover' ? <DiscoverStep {...props} />
        : shown === 'products' ? <ProductsStep {...props} />
        : shown === 'extras' ? <ExtrasStep {...props} />
        : <ProgressStep {...props} />}
    </div>
  </div>;
}
