import { WorkflowStepper } from './stepper';
import { t } from '../../texts';
import { Icon } from '../../lib';
import { ProjectSettingRow as Row, Section, Switch } from '../service';
import * as wf from '../../server/workflows';
import type { Edit } from './shared';
export function LoopSettings({ draft, edit, readOnly }: { draft: wf.Workflow; edit: Edit; readOnly: boolean }) {
  const settings = wf.settingsOf(draft);
  type Settings = typeof settings;
  const set = <K extends keyof Settings>(key: K, value: Settings[K]) => edit((d) => { d.settings = wf.settingsOf(d); d.settings[key] = value; });
  const flag = (key: 'tests' | 'testsFirst' | 'agentReview' | 'planReview' | 'mockupApprovalBeforePlanning', label: string, hint?: string) => <Row label={label} hint={hint}><span class="wfb-flag">{!readOnly && <Switch label={label} on={settings[key]} disabled={key === 'testsFirst' && !settings.tests} onChange={(on) => set(key, on)} />}<span>{settings[key] ? t('workflows.common.on') : t('workflows.common.off')}</span></span></Row>;
  const count = (key: 'fullRounds' | 'approvalFromRound' | 'stuckPoints' | 'stuckSharePercent' | 'stuckRounds', label: string, max: number, hint?: string, unit?: string) => <div class="wfb-setting-number"><Row label={label}>{readOnly ? <span>{settings[key]}{unit}</span> : <WorkflowStepper value={settings[key]} label={label} max={max} unit={unit} onChange={(v) => set(key, v)} />}</Row>{hint && <p class="wfb-setting-hint">{hint}</p>}</div>;
  return <div class="wfb-settings">
    <Section title={t('workflows.settings.general')}><Row label={t('workflows.list.name')} id="wfb-name">{readOnly ? <span>{draft.name}</span> : <input class="input" id="wfb-name" aria-label={t('workflows.settings.name')} value={draft.name} onInput={(e) => { const value = e.currentTarget.value; edit((d) => { d.name = value; }); }} />}</Row></Section>
    <Section title={t('workflows.settings.tests')}>{flag('tests', t('workflows.settings.write_tests'))}{flag('testsFirst', t('workflows.settings.tests_first'))}</Section>
    <Section title={t('workflows.settings.review')}>{flag('agentReview', t('workflows.settings.agent_review'))}{flag('planReview', t('workflows.settings.plan_review'))}<Row label={t('workflows.settings.vendor')}><div class="wfb-vendors" role="group" aria-label={t('workflows.settings.vendor')}>{[wf.ReviewVendorRule.OTHER_PREFERRED, wf.ReviewVendorRule.OTHER_REQUIRED, wf.ReviewVendorRule.ANY].map((r) => { const label = r === wf.ReviewVendorRule.OTHER_PREFERRED ? t('workflows.settings.other_preferred') : r === wf.ReviewVendorRule.OTHER_REQUIRED ? t('workflows.settings.other_required') : t('workflows.settings.any'); return readOnly ? settings.reviewVendor === r && <span key={r}>{label}</span> : <button class="btn" type="button" key={r} aria-pressed={settings.reviewVendor === r} onClick={() => set('reviewVendor', r)}><Icon name={settings.reviewVendor === r ? 'circle-check' : 'circle'} size={14} />{label}</button>; })}</div></Row>{count('fullRounds', t('workflows.settings.rounds'), 20, t('workflows.settings.rounds_hint'))}{count('approvalFromRound', t('workflows.settings.approval'), 100, t('workflows.settings.approval_hint'))}</Section>
    <Section title={t('workflows.settings.stuck')}>{count('stuckPoints', t('workflows.settings.points'), 10000, t('workflows.settings.points_hint'))}{count('stuckSharePercent', t('workflows.settings.share'), 100, t('workflows.settings.share_hint'), '%')}{count('stuckRounds', t('workflows.settings.stuck_rounds'), 100, t('workflows.settings.stuck_rounds_hint'))}</Section>
    <Section title={t('workflows.settings.design')}>{flag('mockupApprovalBeforePlanning', t('workflows.settings.mockups'))}</Section>
  </div>;
}
