// The pieces of the Extras step that only draw: the complexity bar and the side panel of a cell or of an As you go row.
import type { ComponentChildren } from 'preact';
import { Icon } from '../../lib';
import { t } from '../../texts';
import { CAPS, duration, eligible, estimateOf, type Cap, type Estimate, type ExtrasComponent, type Level } from './extras-model';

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

/** The panel of a cell: what the extra does for one component. */
export function CellPanel({ component, cap, on, repo }: { component: ExtrasComponent; cap: Cap; on: boolean; repo: string }) {
  const head = <Head icon={component.shared ? 'layers' : 'component'} title={component.name} sub={capName(cap)} path={component.path} />;
  const estimate = estimateOf(component[cap]);
  if (!eligible(component[cap])) {
    const cell = component[cap];
    return <div class="ex-detail">{head}<p class="ex-none"><Icon name="minus" size={14} />{absentText(cap, 'absent' in cell ? cell.absent : 'none')}</p></div>;
  }
  const tests = cap === 'tests';
  const values = { component: component.name, count: estimate?.count ?? 0, repo };
  return <div class="ex-detail">{head}
    <div class="ex-row">
      {on ? <span class="ex-tag accent"><Icon name="check" size={12} />{t('import_center.extras.in_import')}</span> : <span class="ex-tag outline">{t('import_center.extras.not_selected')}</span>}
      {component.shared && <span class="ex-tag info"><Icon name="layers" size={11} />{t('import_center.extras.shared')}</span>}
    </div>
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

/** The panel of an As you go row: how the extra is added when an agent needs it. */
export function GoPanel({ cap, on, repo, components }: { cap: Cap; on: boolean; repo: string; components: string[] }) {
  const tests = cap === 'tests';
  return <div class="ex-detail">
    <Head icon={CAP_ICON[cap]} title={capName(cap)} sub={t('import_center.extras.go_name')} />
    <div class="ex-row">{on ? <span class="ex-tag accent"><Icon name="check" size={12} />{t('import_center.extras.on')}</span> : <span class="ex-tag outline">{t('import_center.extras.off')}</span>}</div>
    <div class="ex-est"><Icon name="timer" size={12} />{t(tests ? 'import_center.extras.go_tests_cost' : 'import_center.extras.go_ui_cost')}</div>
    <Section icon="route" title={t('import_center.extras.go_how')}>
      <ol class="ex-steps">{tests
        ? <><li>{t('import_center.extras.go_tests_1')}</li><li>{t('import_center.extras.go_tests_2')}</li><li>{t('import_center.extras.go_tests_3')}</li></>
        : <><li>{t('import_center.extras.go_ui_1')}</li><li>{t('import_center.extras.go_ui_2')}</li><li>{t('import_center.extras.go_ui_3')}</li></>}</ol>
    </Section>
    <Section icon="git-pull-request" title={t('import_center.extras.repo_changes', { repo })}><p>{t('import_center.extras.go_repo')}</p></Section>
    <Section icon="shield-check" title={t('import_center.extras.go_gain')}><p>{tests ? t('import_center.extras.go_tests_gain') : t('import_center.extras.go_ui_gain')}</p></Section>
    <Section icon="clock" title={t('import_center.extras.go_compared')}><p>{tests ? t('import_center.extras.go_tests_compared') : t('import_center.extras.go_ui_compared')}</p></Section>
    {components.length > 0 && <Section icon="layers" title={t('import_center.extras.go_where')}><p>{components.join(', ')}</p></Section>}
  </div>;
}

export { CAPS };
