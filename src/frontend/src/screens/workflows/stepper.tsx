import { Icon } from '../../lib';
import { t } from '../../texts';
export function WorkflowStepper({ value, min = 1, max = 100, label, unit, disabled, less, more, onChange }: { value: number | undefined; min?: number; max?: number; label: string; less?: string; more?: string; unit?: string; disabled?: boolean; onChange: (v: number) => void }) {
  return <div class="wfb-stepper"><button class="btn icon" type="button" aria-label={less ?? t('workflows.settings.less', { name: label })} disabled={disabled || value === undefined || value <= min} onClick={() => onChange(Math.max(min, value! - 1))}><Icon name="minus" size={13} /></button><b class="num">{value ?? '—'}</b><button class="btn icon" type="button" aria-label={more ?? t('workflows.settings.more', { name: label })} disabled={disabled || value === undefined || value >= max} onClick={() => onChange(Math.min(max, value! + 1))}><Icon name="plus" size={13} /></button>{unit && <span class="muted">{unit}</span>}</div>;
}
