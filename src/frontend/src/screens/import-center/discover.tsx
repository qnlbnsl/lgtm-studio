// The Discover step of the Import center: the live map of the repository beside what the scouts found.
// The map is the Architecture page of the repository. The list is the project's discovery record.
import { useEffect, useState } from 'preact/hooks';
import type { ArchitectureState } from '@lgtm/api/architecture';
import type { Project } from '../../types';
import { machineOf } from '../../data';
import { cx, href, Icon } from '../../lib';
import { t } from '../../texts';
import { captureSession } from '../../server/sync';
import { jobRunning, watchArchitecture } from '../../server/architecture';
import { ArchitecturePage } from '../architecture/page';
import { scanShare } from '../architecture/logic';
import type { StepProps } from './index';
import '../../css/import-discover.css';

type Part = NonNullable<Project['importDiscovery']>[number];

/** The parts in the order the scouts take them. */
export const DISCOVERY_PARTS = ['products', 'dependencies', 'interface', 'tests', 'architecture'] as const;
/** The states in which a part is finished. */
const FINISHED = new Set(['reported', 'reused', 'partial', 'mapped']);
/** The states that leave a part uncertain. */
const UNCERTAIN = new Set(['partial', 'failed', 'interrupted', 'blocked']);
const STATE_TONE: Record<string, string> = { reported: 'ok', mapped: 'ok', reused: 'ok', working: 'run', failed: 'bad', interrupted: 'bad', blocked: 'warn', partial: 'warn' };

/** Whether the scouts are still reading the repository. */
export function discoveryRunning(project: Project): boolean {
  const parts = project.importDiscovery ?? [];
  if (!parts.length) return true;
  return parts.some((part) => part.state === 'pending' || part.state === 'working');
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
const FOUND_TEXTS = { areas: 'import_center.discover.found.areas', screens: 'import_center.discover.found.screens', endpoints: 'import_center.discover.found.endpoints' } as const;
const partName = (part: string): string => part in PART_TEXTS ? t(PART_TEXTS[part as keyof typeof PART_TEXTS]) : part;
const stateName = (state: string): string => state in STATE_TEXTS ? t(STATE_TEXTS[state as keyof typeof STATE_TEXTS]) : state;

export function DiscoverStep({ s, project, next }: StepProps) {
  const scope = captureSession();
  const [state, setState] = useState<ArchitectureState>();
  useEffect(() => {
    if (!scope) return undefined;
    return watchArchitecture(scope, project.repo, setState, () => undefined);
  }, [scope, project.repo]);

  const parts: Part[] = [...(project.importDiscovery ?? [])].sort((a, b) => DISCOVERY_PARTS.indexOf(a.part as never) - DISCOVERY_PARTS.indexOf(b.part as never));
  const running = discoveryRunning(project);
  const repo = s.repos.find((r) => r.id === project.repo);
  const name = repo?.name ?? project.name;
  const job = state?.job;
  const share = job && jobRunning(job) ? scanShare(job) : null;
  const counts = state?.graph?.counts;
  const uncertain = parts.filter((part) => UNCERTAIN.has(part.state));
  const toolchains = parts.find((part) => part.part === 'dependencies' && FINISHED.has(part.state))?.detail;
  const machine = machineOf(s, project.machine)?.name ?? '';

  return <section class="dc" aria-label={t('import_center.discover.title')} data-running={running ? 'true' : 'false'}>
    <header class="dc-head">
      <div class="dc-title">
        <h2>{t(running ? 'import_center.discover.running' : 'import_center.discover.done', { name })}</h2>
        <p class="muted">{running ? t('import_center.discover.sub', { machine, branch: project.branch }) : t('import_center.discover.done_sub')}</p>
      </div>
      {running && <div class="dc-progress">
        <span class="muted num">{job && jobRunning(job) && job.filesTotal
          ? t('import_center.discover.files', { done: job.filesDone.toLocaleString(), total: job.filesTotal.toLocaleString() })
          : t('import_center.discover.counting')}</span>
        <div class={cx('dc-bar', share === null && 'indeterminate')} role="progressbar" aria-valuemin={0} aria-valuemax={100} {...(share !== null && { 'aria-valuenow': Math.round(share * 100) })}>
          <i style={share !== null ? { width: `${Math.round(share * 100)}%` } : undefined} />
        </div>
      </div>}
    </header>
    <div class="dc-map" aria-label={t('import_center.discover.map')}>
      {s.server.agentMode ? <ArchitecturePage key={project.repo} s={s} project={project} /> : <p class="dc-map-empty">{t('import_center.discover.map_sample')}</p>}
    </div>
    <aside class="dc-panel">
      <section class="dc-sec">
        <h3>{t('import_center.discover.found')}</h3>
        <div class="dc-found">
          {([['areas', counts?.areas], ['screens', counts?.screens], ['endpoints', counts?.endpoints]] as const).map(([key, value]) => <div key={key} class="dc-count">
            <b class="num">{value ?? 0}</b><span>{t(FOUND_TEXTS[key])}</span>
          </div>)}
        </div>
      </section>
      <section class="dc-sec">
        <h3>{t('import_center.discover.parts')}</h3>
        {parts.length ? <ul class="dc-parts">
          {parts.map((part) => {
            const path = part.workerId ? `/p/${project.id}/conversation/${part.workerId}` : part.part === 'architecture' ? `/r/${project.repo}/design/architecture` : '';
            return <li key={part.part} class="dc-part" data-state={part.state}>
              {path ? <a href={href(path)}>{partName(part.part)}</a> : <span>{partName(part.part)}</span>}
              <span class={cx('dc-tag', STATE_TONE[part.state])}>{stateName(part.state)}</span>
              {part.detail && <small>{part.detail}</small>}
            </li>;
          })}
        </ul> : <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      <section class="dc-sec">
        <h3>{t('import_center.discover.uncertain')}{uncertain.length > 0 && <span class="dc-end num">{uncertain.length}</span>}</h3>
        {uncertain.length ? uncertain.map((part) => <div key={part.part} class="dc-unsure">
          <Icon name="circle-help" size={14} /><span>{partName(part.part)}</span>
          {part.detail && <small>{part.detail}</small>}
        </div>) : <p class="muted">{t('import_center.discover.nothing')}</p>}
      </section>
      {toolchains && <section class="dc-sec">
        <h3>{t('import_center.discover.toolchains')}</h3>
        <div class="dc-tools"><span class="dc-tag">{toolchains}</span></div>
      </section>}
      <footer class="dc-next">
        {running ? <p class="dc-log" role="status"><span class="on">{job && jobRunning(job) && job.activity ? `› ${job.activity}` : `› ${t('import_center.discover.state.working')}`}</span></p>
          : <>
            <span class="dc-tag ok"><Icon name="circle-check" size={12} />{t('import_center.discover.complete')}</span>
            {uncertain.length > 0 && <p class="muted">{t('import_center.discover.open_questions', { count: uncertain.length })}</p>}
            <button type="button" class="btn primary" onClick={next}>{t('import_center.discover.choose')}<Icon name="arrow-right" size={14} /></button>
          </>}
      </footer>
    </aside>
  </section>;
}
