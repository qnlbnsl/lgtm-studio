// The Discover step of the Import center shows the assignment's map and the scouts' reports.
import { useState } from 'preact/hooks';
import { ArchitectureJobStage, ImportDiscoveryDecision, type ArchitectureJob } from '@lgtm/api/architecture';
import { ImportStatus } from '@lgtm/api/projects';
import type { Project, State } from '../../types';
import { machineOf } from '../../data';
import { cx, href, Icon } from '../../lib';
import { fullyPaused } from '../../project-run';
import { t } from '../../texts';
import { decideDiscovery, jobRunning } from '../../server/architecture';
import { captureSession, reason } from '../../server/sync';
import { failureText, jobEndedBadly } from '../architecture/logic';
import { ReviewDeliverables } from './review-deliverables';
import { deliverablesReady } from './waits';
import { selectedProducts } from './products-logic';
import { DiscoveryMap, useDiscoveryMap } from './discover-map';
import type { StepId, StepProps } from './index';
import '../../css/import-discover.css';

type Part = NonNullable<Project['importDiscovery']>[number];

const DISCOVERY_PARTS: readonly string[] = ['products', 'interface', 'dependencies', 'tests', 'architecture'];
/** The states that leave a part uncertain. */
const UNCERTAIN = new Set(['partial', 'failed', 'interrupted', 'blocked']);
const STATE_TONE: Record<string, string> = { failed: 'bad', interrupted: 'bad', blocked: 'warn', partial: 'warn' };

const active = (part: Part) => part.state === 'pending' || part.state === 'working';

/** Whether a part of the discovery has the result that the later steps need. */
export const hasResult = (part: Part): boolean => part.state === 'reused' || part.state === (part.part === 'architecture' ? 'mapped' : 'reported');

/** Whether the import still waits for the scouts. */
export function discoveryRunning(project: Project): boolean {
  const parts = project.importDiscovery ?? [];
  if (!parts.length) return true;
  return parts.some((part) => active(part) && !part.waived);
}

/** Whether every part has ended and one of them left no result, so the owner decides how the import goes on. */
export function discoveryHeld(project: Project): boolean {
  return !discoveryRunning(project) && !!project.importDiscovery?.some(part => !hasResult(part) && !part.waived);
}

/** A lead whose sign-in is renewed starts again without the owner, so its import has not stopped. */
export function discoveryStopped(s: State, project: Project): boolean {
  const lead = s.agents.find(a => a.id === project.lead);
  // A pause stops the lead too, and its end starts the lead again.
  if (lead?.renewingSignIn || project.pause) return false;
  return lead?.state === 'failed' || lead?.state === 'stopped' || lead?.state === 'stopping';
}

const PART_TEXTS = {
  products: 'import_center.discover.part.products', dependencies: 'import_center.discover.part.dependencies', interface: 'import_center.discover.part.interface',
  tests: 'import_center.discover.part.tests', architecture: 'import_center.discover.part.architecture',
} as const;
const STATE_TEXTS = {
  pending: 'import_center.discover.state.pending', working: 'import_center.discover.state.working',
  interrupted: 'import_center.discover.state.interrupted', partial: 'import_center.discover.state.partial',
  failed: 'import_center.discover.state.failed', blocked: 'import_center.discover.state.blocked',
} as const;
const FINALIZE_TEXTS = {
  pending: 'import_center.discover.state.pending', working: 'import_center.discover.state.working', done: 'import_center.discover.state.done',
} as const;
const partName = (part: string): string => part in PART_TEXTS ? t(PART_TEXTS[part as keyof typeof PART_TEXTS]) : part;
function stateName({ part, state }: Part): string {
  if (part !== 'architecture' && state === 'partial') return t('import_center.discover.report_partial');
  return state in STATE_TEXTS ? t(STATE_TEXTS[state as keyof typeof STATE_TEXTS]) : state;
}

function ProgressBar({ label, done, total }: { label: string; done: number; total: number }) {
  return <div class="dc-bar" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={total} aria-valuenow={done}>
    <i style={{ width: `${100 * done / total}%` }} />
  </div>;
}

function DiscoveryPart({ project, part, path, job, decides }: {
  project: Project; part: Part; path: string; job?: ArchitectureJob; decides: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const id = 'dc-part-' + part.part;
  const done = hasResult(part);
  const paused = part.state === 'working' && !part.waived && fullyPaused(project);
  const working = !part.waived && part.state === 'working' && !paused;
  const attention = !done && !part.waived && !active(part);
  const describing = working && job && jobRunning(job) && job.stage === ArchitectureJobStage.DESCRIBING ? job : undefined;
  const count = describing?.descriptionsRequired
    ? { done: describing.descriptionsDone, total: describing.descriptionsRequired } : undefined;
  const name = partName(part.part);
  const decide = async (decision: ImportDiscoveryDecision) => {
    const scope = captureSession();
    if (!scope || busy) return;
    setBusy(true); setError('');
    try { await decideDiscovery(scope, project.id, part.part, decision, (part.part === 'architecture' ? part.jobId : part.workerId) ?? ''); } catch (e) { setError(reason(e)); }
    setBusy(false);
  };
  return <li class={cx('dc-part', done && 'done')} data-part={part.part} data-state={part.state}>
    <Icon name={done ? 'circle-check' : part.waived ? 'minus' : paused ? 'pause' : working ? 'loader-circle' : attention ? 'circle-help' : 'clock'}
      size={14} class={working ? 'auth-spin' : undefined} />
    {path ? <a id={id} href={href(path)}>{name}</a> : <b id={id}>{name}</b>}
    <span class={attention ? cx('dc-tag', STATE_TONE[part.state]) : 'dc-state num'}>
      {done ? t('import_center.discover.state.reported') : part.waived ? t('import_center.discover.skipped') : paused ? t('pause.word')
        : count ? t('import_center.progress.measures.of', { count: count.done, total: count.total }) : stateName(part)}
    </span>
    {describing && <div class="dc-descriptions">
      {count && <ProgressBar label={name} {...count} />}
      <small>{t('import_center.discover.describing')}</small>
    </div>}
    {!done && !working && part.detail && <small>{part.detail}</small>}
    {decides && (part.waived || attention) && <span class="dc-acts" role="group" aria-label={attention ? t('import_center.discover.attention') : name}>
      <button type="button" class="btn sm" disabled={busy} aria-describedby={id} onClick={() => decide(ImportDiscoveryDecision.RETRY)}>
        <Icon name="refresh-cw" size={13} />{t('import_center.discover.restart')}</button>
      {!part.waived && <button type="button" class="btn sm ghost" disabled={busy} aria-describedby={id} onClick={() => decide(ImportDiscoveryDecision.GO_ON)}>
        {t('import_center.discover.skip')}</button>}
    </span>}
    {error && <small class="dc-refused" role="alert">{error}</small>}
  </li>;
}

/** The lead's own last step, after every part has its result: it resolves the products and completes its draft. */
function Finalize({ project, state }: { project: Project; state: 'pending' | 'working' | 'done' }) {
  const paused = state === 'working' && fullyPaused(project);
  const working = state === 'working' && !paused;
  return <li class={cx('dc-part', state === 'done' && 'done')} data-part="finalize" data-state={state}>
    <Icon name={state === 'done' ? 'circle-check' : paused ? 'pause' : working ? 'loader-circle' : 'clock'} size={14} class={working ? 'auth-spin' : undefined} />
    <a href={href(`/p/${project.id}/conversation/${project.lead}`)}>{t('import_center.discover.part.finalize')}</a>
    <span class="dc-state num">{paused ? t('pause.word') : t(FINALIZE_TEXTS[state])}</span>
  </li>;
}

export function DiscoverStep({ s, project, next, nextStep, settled, skipped }: StepProps & { nextStep?: StepId; settled: boolean; skipped: boolean }) {
  const parts: Part[] = [...(project.importDiscovery ?? [])].sort((a, b) => DISCOVERY_PARTS.indexOf(a.part) - DISCOVERY_PARTS.indexOf(b.part));
  const architecture = parts.find(p => p.part === 'architecture');
  const name = s.repos.find(r => r.id === project.repo)?.name ?? project.name;
  const single = skipped && parts.some(p => p.part === 'products' && ['reported', 'reused'].includes(p.state));
  const products = parts.find(p => p.part === 'products');
  const certain = products && ['reported', 'reused', 'mapped'].includes(products.state);
  const selected = selectedProducts(s, project);
  const map = useDiscoveryMap(s, project, name, architecture?.jobId ?? '', single);
  const job = architecture && map.job;
  const stopped = !settled && discoveryStopped(s, project);
  const failed = job && jobEndedBadly(job) ? failureText(job) : '';
  // The part keeps the reason that the server stored. A job that just ended precedes it.
  const incomplete = architecture && UNCERTAIN.has(architecture.state) ? architecture.detail || failed || stateName(architecture) : failed;
  const paused = fullyPaused(project);
  // A question about the products hands the import to the owner, so it ends the step too.
  const finalize = settled || project.importFinalized || nextStep ? 'done' : project.importDiscoverySettled && !stopped ? 'working' : 'pending';
  const running = !settled && !stopped && (discoveryRunning(project) || finalize === 'working') && !incomplete;
  const machineRecord = machineOf(s, project.machine);
  // The server ends each part that stalls or never starts, so every part comes to the owner or to its result.
  const held = parts.some(p => !hasResult(p) && !p.waived);
  const done = parts.filter(hasResult).length + (finalize === 'done' ? 1 : 0);
  const total = parts.length + 1;
  const mapped = map.available && !held && !running && !stopped && !incomplete && (architecture?.state === 'mapped' || architecture?.state === 'reused');
  const title = stopped ? 'import_center.discover.stopped' : incomplete ? 'import_center.discover.incomplete'
    : finalize === 'working' ? 'import_center.discover.done'
    : running ? (architecture ? 'import_center.discover.running' : 'import_center.discover.reading')
    : mapped ? 'import_center.discover.done' : 'import_center.discover.ended';
  const machine = machineRecord?.name ?? project.machine;
  // The status of the import above names the reason of a stop.
  const sub = stopped ? '' : incomplete ||
    (mapped ? t('import_center.discover.done_sub') : t('import_center.discover.sub', { machine, branch: project.branch }));
  // Studio repeats the map also after Define. The explorers belong to Define.
  const decides = (part: Part) => !project.importEndRequested && (!settled || part.part === 'architecture' && project.importStatus === ImportStatus.IN_PROGRESS);

  return <section class="dc" aria-label={t('import_center.discover.title')} data-running={running && !paused ? 'true' : 'false'}>
    <header class="dc-head">
      <div class="dc-title">
        <h2>{running && paused ? name : t(title, { name })}</h2>
        {sub && <p class="muted">{sub}</p>}
      </div>
    </header>
    {architecture && <DiscoveryMap map={map} />}
    <aside class="dc-panel">
      <section class="dc-sec" aria-label={t('import_center.discover.progress')}>
        <h3>{t('import_center.discover.progress')}
          {parts.length > 0 && <span class="dc-end num">{t('import_center.discover.done_count', { done, total })}</span>}
        </h3>
        {parts.length ? <>
          <ProgressBar label={t('import_center.discover.progress')} done={done} total={total} />
          <ul class="dc-parts">
            {parts.map(part => {
              const path = part === architecture ? map.path() : part.workerId ? `/p/${project.id}/conversation/${part.workerId}` : '';
              return <DiscoveryPart key={part.part} project={project} part={part} path={path}
                job={part === architecture ? job : undefined} decides={decides(part)} />;
            })}
            <Finalize project={project} state={finalize} />
          </ul>
        </> : <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      {architecture && <section class="dc-sec">
        <h3>{t('import_center.discover.found')}</h3>
        <div class="dc-found">
          {([[t('import_center.step.products'), map.products.length], [t(map.available ? 'import_center.discover.entries' : 'import_center.discover.visible_entries'), map.entries],
            [t('import_center.discover.packages'), map.packages]] as const).map(([label, value]) => <div key={label} class="dc-count">
            <b class="num">{value}</b><span>{label}</span>
          </div>)}
        </div>
      </section>}
      <section class="dc-sec">
        <h3>{t('import_center.discover.parts')}</h3>
        {selected && <span class="muted">{t('import_center.discover.selected', { products: selected })}</span>}
        {map.products.length ? map.products.map(label => <div class="dc-product" key={label}><Icon name="package" size={15} />{label}
          <span class={cx('dc-tag dc-end', certain && 'ok')}>
            {certain && <Icon name="check" size={11} />}
            {certain ? t('import_center.discover.certain') : products && UNCERTAIN.has(products.state) ? stateName(products) : t('import_center.discover.in_review')}
          </span>
        </div>)
          : <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      <section class="dc-sec">
        <h3>{t('import_center.discover.uncertain')}{map.uncertain.length > 0 && <span class="dc-end num">{map.uncertain.length}</span>}</h3>
        {map.uncertain.map(({ label, detail }) => <div key={label} class="dc-unsure">
          <Icon name="circle-help" size={14} /><span>{label}</span>
          {detail && <small>{detail}</small>}
        </div>)}
        {!map.uncertain.length && <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      {map.tools.length > 0 && <section class="dc-sec">
        <h3>{t('import_center.discover.toolchains')}</h3>
        <div class="dc-tools">{map.tools.map(tool => <span class="dc-tag" key={tool}>{tool}</span>)}</div>
      </section>}
      <footer class="dc-next">
        {mapped && <span class="dc-tag ok"><Icon name="circle-check" size={12} />{t('import_center.discover.complete')}</span>}
        <ReviewDeliverables project={project} />
        {nextStep && <button type="button" class={cx('btn', !deliverablesReady(project) && 'primary')} onClick={next}>
          {t(nextStep === 'products' ? 'import_center.discover.choose' : 'import_center.step.extras')}<Icon name="arrow-right" size={14} />
        </button>}
      </footer>
    </aside>
  </section>;
}
