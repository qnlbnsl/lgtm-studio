import { useState } from 'preact/hooks';
import { toast } from '../actions';
import { budget, importLevels, levels } from '../resource-usage';
import { failure, setResourceUsage } from '../server/settings';
import { captureSession } from '../server/sync';
import { t } from '../texts';
import type { Machine, Project } from '../types';
import { SettingHelp } from '../ui';

const name = ({ level }: typeof levels[number]) => t(`resources.${level}`);
export const machineBudget = (machine: Machine) => name(budget(machine.resourceUsage));

type Props = { machine: Machine; project?: Project; draft?: { level: string; busy: boolean; choose: (level: string) => void } };

export function ResourceUsage({ machine, project, draft }: Props) {
  const [busy, setBusy] = useState(false);
  const [scope] = useState(captureSession);
  const choices = project ? importLevels(machine.resourceUsage) : levels;
  const current = project ? draft?.level ?? project.importExtras?.resourceUsage ?? '' : budget(machine.resourceUsage).level;
  const limited = current && !choices.some(l => l.level === current);

  const send = async (level: string) => {
    if (draft) return draft.choose(level);
    if (busy || !scope?.isCurrent()) return;
    setBusy(true);
    try {
      await setResourceUsage(machine.id, level, project?.id);
      if (scope.isCurrent()) toast(t('resources.saved', { name: project?.name ?? machine.name, level: name(budget(level || machine.resourceUsage)) }));
    } catch (e) {
      if (scope.isCurrent()) toast(failure(e), 'error');
    } finally {
      if (scope.isCurrent()) setBusy(false);
    }
  };
  return <span class="resource-usage" aria-busy={busy}>
    {project && <span>{t('resources.label')}</span>}
    <select class="select" aria-label={project ? t('resources.import') : t('resources.machine', { name: machine.name })}
      value={current} disabled={busy || draft?.busy || (!choices.length && !limited)} onChange={event => void send(event.currentTarget.value)}>
      {project && <option value="">{t('resources.inherit', { level: machineBudget(machine) })}</option>}
      {limited && <option value={current} disabled>{t('resources.limited', { level: machineBudget(machine) })}</option>}
      {choices.map(l => <option key={l.level} value={l.level}>{name(l)}</option>)}
    </select>
    <SettingHelp label={t('resources.about')} icon="info">
      <span>{t('resources.explain', { machine: machine.name })}</span>
      {levels.map(l => <span key={l.level}>{t('resources.targets', { ...l, level: name(l) })}</span>)}
      <span>{t('resources.reserve')}</span>
      {machine.status === 'online' && machine.cpu != null && machine.mem != null &&
        <span>{t('resources.load', { cpu: machine.cpu, memory: machine.mem })}
          {machine.diskPressure != null && ' ' + t('resources.stall', { stall: machine.diskPressure })}</span>}
    </SettingHelp>
  </span>;
}
