// The Import center: the Command center tab of an import project.
//
// The owner decided on 2026-12-20 that an import project's Command center tab is replaced by this wizard.
// The steps are Discover, Products, Extras and Import. Each step lives in its own file in this folder,
// with its own stylesheet and its own block of texts, so the steps can be built side by side.
// The design is docs/specs/2026-12-20-import-wizard/ (plan.md, brief.md and mockups/).
import type { Project, State } from '../../types';
import { go, Icon, useRoute } from '../../lib';
import { t } from '../../texts';
import { DiscoverStep, discoveryRunning } from './discover';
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
  return project.kind === 'import';
}

/** The Import lead's scope questions that the Extras step answers. */
const EXTRAS_CHOICES = new Set(['testing', 'design_source', 'coverage', 'environment', 'previews']);

const choiceRequests = (s: State, project: Project, wanted: (choice: string) => boolean) =>
  s.requests.filter((r) => r.project === project.id && r.importChoice !== undefined && wanted(r.importChoice));

/**
 * Whether the Products step is skipped. A repository with one product gets no products question, so after discovery has
 * finished and the Import lead has asked nothing about products, the step has nothing to choose.
 */
export function skipsProducts(s: State, project: Project): boolean {
  if (discoveryRunning(project)) return false;
  const asked = choiceRequests(s, project, (choice) => choice === 'products').length > 0;
  const later = choiceRequests(s, project, (choice) => EXTRAS_CHOICES.has(choice)).length > 0;
  return !asked && later;
}

/** The step the import has reached, from the real state of the project. */
export function reachedStep(s: State, project: Project): StepId {
  if (discoveryRunning(project)) return 'discover';
  const open = (wanted: (choice: string) => boolean) => choiceRequests(s, project, wanted).some((r) => r.status === 'open');
  if (open((choice) => choice === 'products')) return 'products';
  if (!skipsProducts(s, project) && !choiceRequests(s, project, (choice) => choice === 'products').length) return 'products';
  if (open((choice) => EXTRAS_CHOICES.has(choice))) return 'extras';
  const extras = choiceRequests(s, project, (choice) => EXTRAS_CHOICES.has(choice));
  return extras.length ? 'import' : 'extras';
}

const stepPath = (project: Project, step: StepId): string => `/p/${project.id}/center/${step}`;

export function ImportCenter({ s, project }: { s: State; project: Project }) {
  const route = useRoute();
  const reached = reachedStep(s, project);
  const skipped = skipsProducts(s, project);
  const reachedAt = STEPS.indexOf(reached);
  const asked = route.parts[3] as StepId | undefined;
  const askedAt = asked ? STEPS.indexOf(asked) : -1;
  // A step of the address opens only when the import has reached it, and a skipped step never opens.
  const shown: StepId = asked && askedAt >= 0 && askedAt <= reachedAt && !(asked === 'products' && skipped) ? asked : reached;
  const open = (step: StepId) => go(stepPath(project, step));
  const next = () => {
    let at = STEPS.indexOf(shown) + 1;
    if (STEPS[at] === 'products' && skipped) at++;
    open(STEPS[Math.min(at, STEPS.length - 1)]!);
  };
  const props: StepProps = { s, project, next };
  return <div class="page ic" data-main>
    <ol class="ic-steps" aria-label={t('import_center.steps')}>
      {STEPS.map((id, i) => {
        const skip = id === 'products' && skipped;
        const state = id === shown ? 'on' : skip ? 'skipped' : reachedAt > i ? 'done' : '';
        return <li key={id} class={state}>
          <button type="button" disabled={reachedAt < i || skip} aria-current={id === shown ? 'step' : undefined} onClick={() => open(id)}>
            <span class="ic-step-n">{state === 'done' ? <Icon name="check" size={11} /> : i + 1}</span>{t(STEP_NAMES[id])}
            {skip && <span class="ic-skipped">{t('import_center.step.skipped')}</span>}
          </button>
          {i < STEPS.length - 1 && <span class="ic-sep" aria-hidden="true" />}
        </li>;
      })}
    </ol>
    <div class="ic-body">
      {shown === 'discover' ? <DiscoverStep {...props} />
        : shown === 'products' ? <ProductsStep {...props} />
        : shown === 'extras' ? <ExtrasStep {...props} />
        : <ProgressStep {...props} />}
    </div>
  </div>;
}
