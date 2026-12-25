// The pieces of the Extras step that only draw: the complexity bar and the side panel of a cell.
import type { ComponentChildren } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import type { ImportTestSuite } from '@lgtm/api/requests';
import { Icon } from '../../lib';
import { osWord } from '../../server/tests';
import { t } from '../../texts';
import { duration, eligible, estimateOf, type Cap, type Estimate, type ExtrasComponent, type Level } from './extras-model';

export const CAP_ICON: Record<Cap, string> = { tests: 'test-tube-diagonal', ui: 'palette' };
export const capName = (cap: Cap): string => cap === 'tests' ? t('import_center.extras.cap_tests') : t('import_center.extras.cap_ui');

export function levelName(level: Level): string {
  return [t('import_center.extras.level_1'), t('import_center.extras.level_2'), t('import_center.extras.level_3'),
    t('import_center.extras.level_4'), t('import_center.extras.level_5')][level - 1]!;
}

/** The complexity of an extra: five segments, the number and its name. */
export function Complexity({ level }: { level: Level }) {
  return <span class="ex-cx" title={t('import_center.extras.complexity_title', { level })}>
    <span class="ex-cx-bar" aria-hidden="true">{[1, 2, 3, 4, 5].map(i => <i key={i} class={i <= level ? 'on' : ''} />)}</span>
    <b>{level}</b><span class="ex-muted">{levelName(level)}</span>
  </span>;
}

export function Time({ low, high }: { low: number; high: number }) {
  return <span class="ex-time"><Icon name="timer" size={12} /><b>{duration(low, high)}</b></span>;
}

/** What one extra counts: the tests or the screens of a component. */
export function countText(cap: Cap, estimate: Estimate): string {
  return cap === 'tests' ? t('import_center.extras.count_tests', { count: estimate.count }) : t('import_center.extras.count_screens', { count: estimate.count });
}

function Section({ icon, title, children }: { icon: string; title: string; children: ComponentChildren }) {
  return <section class="ex-sec"><h4><Icon name={icon} size={13} />{title}</h4>{children}</section>;
}

interface PanelHead { icon: string; title: string; sub: string; path?: string }
function Head({ icon, title, sub, path }: PanelHead) {
  return <>
    <div class="ex-head"><Icon name={icon} size={16} /><b>{title}</b><span class="ex-faint">·</span><span>{sub}</span></div>
    {path && <div class="ex-path">{path}</div>}
  </>;
}

export const options = [Timing.NOW, Timing.AS_YOU_GO, Timing.SKIP] as const;
export const timingName = (value: Timing) => t(value === Timing.NOW ? 'import_center.extras.now'
  : value === Timing.AS_YOU_GO ? 'import_center.extras.as_you_go' : 'import_center.extras.skip');
export const timingClass = (value: Timing) => value === Timing.NOW ? 'ex-now' : value === Timing.AS_YOU_GO ? 'ex-later' : 'ex-skip';
export const timingIcon = (value: Timing) => value === Timing.NOW ? 'download' : value === Timing.AS_YOU_GO ? 'refresh-cw' : 'x';
export const firstUse = (cap: Cap) => t(cap === 'tests' ? 'import_center.extras.go_tests_cost' : 'import_center.extras.go_ui_cost');

// A line breaks between two words only, so a flag never loses its dash to the line before.
const Commands = ({ lines }: { lines: string[] }) => <pre class="ex-code">{lines.join('\n').split(/(\s+)/)
  .map((word, i) => i % 2 ? word : <span key={i}>{word}</span>)}</pre>;

/** One suite of the test definition with the exact commands and settings that the owner confirms. */
function Suite({ suite, runs = false }: { suite: ImportTestSuite; runs?: boolean }) {
  const facts: [string, ComponentChildren][] = [
    [t('import_center.extras.suite_prepare'), suite.prepare.length > 0 && <Commands lines={suite.prepare} />],
    [t('import_center.extras.suite_commands'), <Commands lines={suite.commands} />],
    [t('import_center.extras.suite_needs'), suite.needs.join(', ')],
    [t('import_center.extras.suite_environment'), suite.environment.length > 0 && <Commands lines={suite.environment} />],
    [t('import_center.extras.suite_writes'), t('import_center.extras.suite_folder')],
    [t('import_center.extras.suite_network'), t(!suite.loopback ? 'import_center.extras.suite_any'
      : suite.prepare.length ? 'import_center.extras.suite_loopback_tests' : 'import_center.extras.suite_loopback')],
    [t('import_center.extras.suite_platforms'), suite.platforms.map(osWord).join(', ')],
  ];
  const title = <><b>{suite.key}</b><span class={runs ? 'ex-tag info' : 'ex-tag outline'}>{t(runs ? 'import_center.extras.suite_runs' : 'import_center.extras.suite_rests')}</span></>;
  const body = <>
    <dl>{facts.map(([name, value]) => value && <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
    <details><summary>{t('import_center.extras.suite_settings')}</summary><pre class="ex-code">{suite.settings}</pre></details>
  </>;
  // The commands of a suite that runs cannot be folded away.
  return runs ? <section class="ex-suite" data-suite={suite.key}><h5>{title}</h5>{body}</section>
    : <details class="ex-suite" data-suite={suite.key}><summary>{title}</summary>{body}</details>;
}

/** The suites that the save confirms. It reports when the end of the last one was on the screen. */
export function RunningSuites({ suites, replaced, onSeen }: { suites: ImportTestSuite[]; replaced: boolean; onSeen: () => void }) {
  const box = useRef<HTMLDivElement>(null), end = useRef<HTMLElement>(null);
  const seen = useRef(onSeen);
  seen.current = onSeen;
  useEffect(() => {
    // The page below 940 pixels scrolls as a whole, so new commands could arrive outside of it.
    if (replaced) box.current?.scrollIntoView({ block: 'nearest' });
    const watch = new IntersectionObserver(entries => { if (entries.some(entry => entry.isIntersecting)) seen.current(); });
    if (end.current) watch.observe(end.current);
    return () => watch.disconnect();
  }, []);
  return <div class="ex-runs" ref={box} tabIndex={0} role="group" aria-label={t('import_center.extras.suites')}>
    {suites.map(suite => <Suite key={suite.key} suite={suite} runs />)}
    <i ref={end} class="ex-runs-end" />
  </div>;
}

/** The panel of a cell: what the extra does for one component. */
export function CellPanel({ component, cap, timing, repo, locked, choose, suites, runs }: {
  component: ExtrasComponent; cap: Cap; timing: Timing; repo: string; locked: boolean; choose: (value: Timing) => void;
  suites: ImportTestSuite[]; runs: (suite: ImportTestSuite) => boolean;
}) {
  const head = <Head icon={component.shared ? 'layers' : 'component'} title={component.name} sub={capName(cap)} path={component.path} />;
  const estimate = estimateOf(component[cap]);
  if (!eligible(component[cap])) {
    const cell = component[cap];
    return <div class="ex-detail">{head}<p class="ex-none"><Icon name="minus" size={14} />{absentText(cap, 'absent' in cell ? cell.absent : 'none')}</p></div>;
  }
  const tests = cap === 'tests';
  // The suites that run stand beside the save. The suites of this component come first.
  const resting = suites.filter(suite => !runs(suite));
  const own = (suite: ImportTestSuite) => suite.components.includes(component.path);
  const values = { component: component.name, count: estimate?.count ?? 0, repo };
  return <div class="ex-detail">{head}
    <div class="ex-options" role="radiogroup" aria-label={t('import_center.extras.pick', { component: component.name, kind: capName(cap) })}>
      {options.map(value => <label key={value} class={timingClass(value)}>
        <input type="radio" name="extra-panel" checked={timing === value} disabled={locked} onChange={() => choose(value)} />
        <Icon name={timingIcon(value)} size={14} /><b>{timingName(value)}</b>
        <span class="ex-muted">{value === Timing.NOW
          ? estimate ? t('import_center.extras.elapsed', { duration: duration(estimate.low, estimate.high) }) : t('import_center.extras.unknown')
          : value === Timing.AS_YOU_GO ? firstUse(cap) : t('import_center.extras.skip_detail')}</span>
      </label>)}
    </div>
    {component.shared && <div><span class="ex-tag info"><Icon name="layers" size={11} />{t('import_center.extras.shared')}</span></div>}
    {timing === Timing.AS_YOU_GO && <Section icon="refresh-cw" title={timingName(timing)}>
      <p>{t(tests ? 'import_center.extras.go_tests_when' : 'import_center.extras.go_ui_when')}</p>
    </Section>}
    {tests && timing === Timing.NOW && (!suites.length || resting.length > 0) && <Section icon="terminal" title={t('import_center.extras.suites_defined')}>
      {suites.length ? [...resting.filter(own), ...resting.filter(suite => !own(suite))].map(suite => <Suite key={suite.key} suite={suite} />)
        : <p>{t('import_center.extras.no_definition')}</p>}
    </Section>}
    {estimate ? <div class="ex-est"><Complexity level={estimate.level} /><Time low={estimate.low} high={estimate.high} /><span class="ex-muted">{countText(cap, estimate)}</span></div>
      : <p>{t('import_center.extras.unknown')}</p>}
    {tests && component.database && <p>{t('import_center.extras.database')}</p>}
    {!tests && component.signIn && <p>{t('import_center.extras.sign_in')}</p>}
    <Section icon="route" title={t('import_center.extras.how')}>
      <ol class="ex-steps">{tests
        ? <><li>{t('import_center.extras.tests_how_1', values)}</li><li>{t('import_center.extras.tests_how_2')}</li><li>{t('import_center.extras.tests_how_3')}</li></>
        : <><li>{t('import_center.extras.ui_how_1', values)}</li><li>{t('import_center.extras.ui_how_2', values)}</li><li>{t('import_center.extras.ui_how_3')}</li></>}</ol>
    </Section>
    <Section icon="git-pull-request" title={t('import_center.extras.repo_changes', values)}><p>{tests ? t('import_center.extras.tests_repo') : t('import_center.extras.ui_repo')}</p></Section>
    <Section icon="shield-check" title={t('import_center.extras.gain')}><p>{tests ? t('import_center.extras.tests_gain') : t('import_center.extras.ui_gain')}</p></Section>
    <Section icon="wrench" title={t('import_center.extras.upkeep')}><p>{tests ? t('import_center.extras.tests_upkeep') : t('import_center.extras.ui_upkeep')}</p></Section>
    <Section icon="clock" title={t('import_center.extras.later')}><p>{tests ? t('import_center.extras.tests_later') : t('import_center.extras.ui_later')}</p></Section>
  </div>;
}

export function absentText(cap: Cap, why: 'none' | 'partial' | 'unknown'): string {
  return why === 'unknown' ? t('import_center.extras.unknown') : why === 'partial' ? t('import_center.extras.absent_partial') : cap === 'tests' ? t('import_center.extras.absent_tests') : t('import_center.extras.absent_ui');
}
