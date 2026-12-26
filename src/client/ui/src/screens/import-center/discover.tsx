// The Discover step of the Import center shows the assignment's map and the scouts' reports.
import { useState } from 'preact/hooks';
import { ImportDiscoveryDecision } from '@lgtm/api/architecture';
import { ImportStatus } from '@lgtm/api/projects';
import type { Project, State } from '../../types';
import { machineOf, resultRoute } from '../../data';
import { cx, href, Icon } from '../../lib';
import { t } from '../../texts';
import { decideDiscovery, jobRunning } from '../../server/architecture';
import { captureSession, reason } from '../../server/sync';
import { failureText, jobEndedBadly, scanShare } from '../architecture/logic';
import { selectedProducts } from './products-logic';
import { DiscoveryMap, useDiscoveryMap } from './discover-map';
import type { StepId, StepProps } from './index';
import '../../css/import-discover.css';

type Part = NonNullable<Project['importDiscovery']>[number];

/** The parts in the order the scouts take them. */
export const DISCOVERY_PARTS = ['products', 'dependencies', 'interface', 'tests', 'architecture'] as const;
/** The states that leave a part uncertain. */
const UNCERTAIN = new Set(['partial', 'failed', 'interrupted', 'blocked']);
const STATE_TONE: Record<string, string> = { reported: 'ok', mapped: 'ok', reused: 'ok', working: 'run', failed: 'bad', interrupted: 'bad', blocked: 'warn', partial: 'warn' };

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
  if (lead?.renewingSignIn) return false;
  return lead?.state === 'failed' || lead?.state === 'stopped' || lead?.state === 'stopping';
}

const PART_TEXTS = {
  products: 'import_center.discover.part.products', dependencies: 'import_center.discover.part.dependencies', interface: 'import_center.discover.part.interface',
  tests: 'import_center.discover.part.tests', architecture: 'import_center.discover.part.architecture',
} as const;
const STATE_TEXTS = {
  pending: 'import_center.discover.state.pending', working: 'import_center.discover.state.working', reported: 'import_center.discover.state.reported',
  interrupted: 'import_center.discover.state.interrupted', reused: 'import_center.discover.state.reused', partial: 'import_center.discover.state.partial',
  failed: 'import_center.discover.state.failed', blocked: 'import_center.discover.state.blocked', mapped: 'import_center.discover.state.mapped',
} as const;
const partName = (part: string): string => part in PART_TEXTS ? t(PART_TEXTS[part as keyof typeof PART_TEXTS]) : part;
function stateName({ part, state }: Part): string {
  if (part !== 'architecture' && state === 'reused') return t('import_center.discover.report_reused');
  if (part !== 'architecture' && state === 'partial') return t('import_center.discover.report_partial');
  return state in STATE_TEXTS ? t(STATE_TEXTS[state as keyof typeof STATE_TEXTS]) : state;
}

/** One part without its result. A part that waits or runs offers nothing. One that ended offers a restart and a skip. */
function OpenPart({ project, part, decides }: { project: Project; part: Part; decides: boolean }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const id = 'dc-open-' + part.part;
  const decide = async (decision: ImportDiscoveryDecision) => {
    const scope = captureSession();
    if (!scope || busy) return;
    setBusy(true); setError('');
    try { await decideDiscovery(scope, project.id, part.part, decision, (part.part === 'architecture' ? part.jobId : part.workerId) ?? ''); } catch (e) { setError(reason(e)); }
    setBusy(false);
  };
  return <div class="dc-unsure" data-part={part.part}>
    <Icon name={part.waived ? 'minus' : part.state === 'working' ? 'loader-circle' : part.state === 'pending' ? 'clock' : 'circle-help'} size={14} class={!part.waived && part.state === 'working' ? 'auth-spin' : undefined} />
    <span class="dc-open"><b id={id}>{partName(part.part)}</b>
      {part.waived ? <span class="dc-tag dc-end">{t('import_center.discover.skipped')}</span>
        : <span class={cx('dc-tag dc-end', STATE_TONE[part.state])}>{stateName(part)}</span>}</span>
    {part.detail && <small>{part.detail}</small>}
    {decides && (part.waived || !active(part)) && <span class="dc-acts">
      <button type="button" class="btn sm" disabled={busy} aria-describedby={id} onClick={() => decide(ImportDiscoveryDecision.RETRY)}>
        <Icon name="refresh-cw" size={13} />{t('import_center.discover.restart')}</button>
      {!part.waived && <button type="button" class="btn sm ghost" disabled={busy} aria-describedby={id} onClick={() => decide(ImportDiscoveryDecision.GO_ON)}>
        {t('import_center.discover.skip')}</button>}
    </span>}
    {error && <small class="dc-refused" role="alert">{error}</small>}
  </div>;
}

export function DiscoverStep({ s, project, next, nextStep, settled, skipped }: StepProps & { nextStep?: StepId; settled: boolean; skipped: boolean }) {
  const parts: Part[] = [...(project.importDiscovery ?? [])].sort((a, b) => DISCOVERY_PARTS.indexOf(a.part as never) - DISCOVERY_PARTS.indexOf(b.part as never));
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
  const running = !settled && !stopped && !incomplete && discoveryRunning(project);
  const machineRecord = machineOf(s, project.machine);
  // The server ends each part that stalls or never starts, so every part comes to the owner or to its result.
  const held = parts.filter(p => !hasResult(p) && !p.waived);
  const groups = [['import_center.discover.attention', held.filter(p => !active(p))], ['import_center.discover.in_progress', held.filter(active)]] as const;
  const mapped = map.available && !held.length && !running && !stopped && !incomplete && (architecture?.state === 'mapped' || architecture?.state === 'reused');
  const title = stopped ? 'import_center.discover.stopped' : incomplete ? 'import_center.discover.incomplete'
    : running ? (architecture ? 'import_center.discover.running' : 'import_center.discover.reading')
    : mapped ? 'import_center.discover.done' : 'import_center.discover.ended';
  const machine = machineRecord?.name ?? project.machine;
  // The status of the import above names the reason of a stop.
  const sub = stopped ? '' : incomplete ||
    (mapped ? t('import_center.discover.done_sub') : t('import_center.discover.sub', { machine, branch: project.branch }));
  const share = job && jobRunning(job) ? scanShare(job) : null;
  const without = parts.filter(p => !hasResult(p) && p.waived);
  const uncertain = map.uncertain.length + without.length;
  // Studio repeats the map also after Define. The explorers belong to Define.
  const decides = (part: Part) => !project.importEndRequested && (!settled || part.part === 'architecture' && project.importStatus === ImportStatus.IN_PROGRESS);

  return <section class="dc" aria-label={t('import_center.discover.title')} data-running={running ? 'true' : 'false'}>
    <header class="dc-head">
      <div class="dc-title">
        <h2>{t(title, { name })}</h2>
        {sub && <p class="muted">{sub}</p>}
      </div>
      {running && job && jobRunning(job) && <div class="dc-progress">
        <span class="muted num">{job.filesTotal
          ? t('import_center.discover.files', { done: job.filesDone.toLocaleString(), total: job.filesTotal.toLocaleString() })
          : t('import_center.discover.counting')}</span>
        <div class={cx('dc-bar', share === null && 'indeterminate')} role="progressbar" aria-valuemin={0} aria-valuemax={100} {...(share !== null && { 'aria-valuenow': Math.round(share * 100) })}>
          <i style={share !== null ? { width: `${Math.round(share * 100)}%` } : undefined} />
        </div>
      </div>}
    </header>
    {architecture && <DiscoveryMap map={map} />}
    <aside class="dc-panel">
      {groups.map(([heading, open]) => open.length > 0 && <section key={heading} class="dc-sec" aria-label={t(heading)}>
        <h3>{t(heading)}<span class="dc-end num">{open.length}</span></h3>
        {open.map(part => <OpenPart key={part.part} project={project} part={part} decides={decides(part)} />)}
      </section>)}
      <section class="dc-sec">
        <details>
          <summary>{t('import_center.discover.found')}</summary>
          {parts.length ? <ul class="dc-parts">
            {parts.map((part) => {
              const path = part.part === 'architecture' ? map.path() : part.workerId ? `/p/${project.id}/conversation/${part.workerId}` : '';
              return <li key={part.part} class="dc-part" data-state={part.state}>
                {path ? <a href={href(path)}>{partName(part.part)}</a> : <span>{partName(part.part)}</span>}
                <span class={cx('dc-tag', STATE_TONE[part.state])}>{stateName(part)}</span>
                {part.detail && <small>{part.detail}</small>}
              </li>;
            })}
          </ul> : <p class="muted">{t('import_center.discover.nothing')}</p>}
        </details>
        {architecture && <div class="dc-found">
          {([[t('import_center.step.products'), map.products.length], [t(map.available ? 'import_center.discover.entries' : 'import_center.discover.visible_entries'), map.entries],
            [t('import_center.discover.packages'), map.packages]] as const).map(([label, value]) => <div key={label} class="dc-count">
            <b class="num">{value}</b><span>{label}</span>
          </div>)}
        </div>}
      </section>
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
        <h3>{t('import_center.discover.uncertain')}{uncertain > 0 && <span class="dc-end num">{uncertain}</span>}</h3>
        {without.map(part => <OpenPart key={part.part} project={project} part={part} decides={decides(part)} />)}
        {map.uncertain.map(({ label, detail }) => <div key={label} class="dc-unsure">
          <Icon name="circle-help" size={14} /><span>{label}</span>
          {detail && <small>{detail}</small>}
        </div>)}
        {!uncertain && <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      {map.tools.length > 0 && <section class="dc-sec">
        <h3>{t('import_center.discover.toolchains')}</h3>
        <div class="dc-tools">{map.tools.map(tool => <span class="dc-tag" key={tool}>{tool}</span>)}</div>
      </section>}
      <footer class="dc-next">
        {running && <p class="dc-log" role="status">› {job && jobRunning(job) && job.activity || t('import_center.discover.state.working')}</p>}
        {mapped && <span class="dc-tag ok"><Icon name="circle-check" size={12} />{t('import_center.discover.complete')}</span>}
        <a class="link" href={href(resultRoute(project.id))}>{t('import_center.extras.requirements')}</a>
        {nextStep && <button type="button" class="btn primary" onClick={next}>
          {t(nextStep === 'products' ? 'import_center.discover.choose' : 'import_center.step.extras')}<Icon name="arrow-right" size={14} />
        </button>}
      </footer>
    </aside>
  </section>;
}
