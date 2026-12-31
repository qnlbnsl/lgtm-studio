import { timestampMs, type Timestamp } from '@bufbuild/protobuf/wkt';
import { HarnessUpdateState as State, HarnessUpdateStep as Step, type HarnessMachineUpdate } from '@lgtm/api/harness_settings';
import { useEffect, useLayoutEffect, useState } from 'preact/hooks';
import { closeDialog } from './actions';
import { Icon, cx } from './lib';
import { followHarnessUpdate, retryHarnessUpdate, updateHarness } from './server/harness-settings';
import { captureSession, reason } from './server/sync';
import { t } from './texts';
import { Dialog } from './ui';

const steps = [Step.DOWNLOAD, Step.CHECK_MODELS, Step.RESTART_AGENTS];
const stepName = (step: Step) => t(step === Step.RESTART_AGENTS ? 'harness_update.restart'
  : step === Step.CHECK_MODELS ? 'harness_update.models' : 'harness_update.download');

function duration(start?: Timestamp, end?: Timestamp, now?: number) {
  const until = end ? timestampMs(end) : now;
  if (!start || until === undefined) return '';
  const seconds = Math.max(0, Math.floor((until - timestampMs(start)) / 1000));
  return seconds < 60 ? t('harness_update.seconds', { seconds })
    : t('harness_update.minutes', { minutes: Math.floor(seconds / 60), seconds: String(seconds % 60).padStart(2, '0') });
}

function stepPercent(machine: HarnessMachineUpdate, step: Step) {
  if (step < machine.step) return 100;
  if (step > machine.step) return 0;
  if (step === Step.DOWNLOAD) return machine.downloadPercent;
  if (step === Step.RESTART_AGENTS && machine.agentsTotal) return 100 * machine.agentsRestarted / machine.agentsTotal;
  return undefined;
}

function Steps({ machine, now }: { machine: HarnessMachineUpdate; now?: number }) {
  const times = [machine.startedAt, machine.downloadedAt, machine.modelsCheckedAt, machine.endedAt];
  return <div class="hu-steps">{steps.map((step, index) => {
    const running = step === machine.step;
    const finished = step < machine.step;
    const label = stepName(step);
    const percent = stepPercent(machine, step);
    const value = running && step === Step.RESTART_AGENTS && machine.agentsTotal
      ? machine.agentsRestarted + '/' + machine.agentsTotal
      : duration(times[index], times[index + 1], running ? now : undefined);
    return <div key={step} class={cx('hu-step', running && 'running', finished && 'finished')}>
      <div class="hu-bar" role="progressbar" aria-label={label} aria-valuenow={percent}>
        <i style={{ width: percent === undefined ? '45%' : percent + '%' }} />
      </div>
      <div class="hu-label">
        <span class="truncate">{label}</span>
        <span class="sr">{t(running ? 'harness_update.running' : finished ? 'harness_update.completed' : 'harness_update.waiting')}</span>
        {value && <span class="hu-time">{value}</span>}
      </div>
    </div>;
  })}</div>;
}

function MachineRow({ machine, now, retry }: { machine: HarnessMachineUpdate; now?: number; retry: () => Promise<void> }) {
  const [pending, setPending] = useState(false);
  const { state, machineName, toVersion, agentsRestarted } = machine;
  const fromVersion = machine.fromVersion === toVersion ? '' : machine.fromVersion;
  const running = state === State.RUNNING;
  return <li class={cx('hu-machine', running && 'running')}>
    {running ? <Icon name="loader-circle" size={18} class="spin" title={t('harness_update.updating')} />
      : state === State.UPDATED ? <Icon name="circle-check" size={18} class="success-text" title={t('harness_update.updated')} />
      : <Icon name="circle-alert" size={18} class="error-text" />}
    <div class="grow">
      <div class="hu-line">
        <strong class="truncate" title={machineName}>{machineName}</strong>
        {state === State.ERRORED ? <>
          <span class="hu-note error-text">{t('harness_update.errored', { step: stepName(machine.step) })}</span>
          <button type="button" class="btn sm" disabled={pending} onClick={async () => {
            setPending(true);
            try { await retry(); } finally { setPending(false); }
          }}><Icon name="refresh-cw" size={13} />{t('signins.retry')}</button>
        </> : <>
          {!running && <>
            <span class="hu-note muted">{agentsRestarted > 0 && t('harness_update.restarted', { count: agentsRestarted })}</span>
            <span class="hu-time">{duration(machine.startedAt, machine.endedAt)}</span>
          </>}
          <span class="hu-version">
            {running && fromVersion && <span class="truncate faint" title={fromVersion}>{fromVersion}</span>}
            {running && fromVersion && toVersion && <Icon name="arrow-right" size={11} />}
            {toVersion && <span class="truncate" title={toVersion}>{toVersion}</span>}
          </span>
        </>}
      </div>
      {running && <Steps machine={machine} now={now} />}
    </div>
  </li>;
}

export function UpdateHarnessDialog({ harness, name }: { harness: string; name: string }) {
  const [scope] = useState(captureSession);
  const [updateId, setUpdateId] = useState('');
  const [machines, setMachines] = useState<HarnessMachineUpdate[]>([]);
  const [offset, setOffset] = useState<number>();
  const [, tick] = useState(0);
  const [error, setError] = useState('');
  const title = t('harness_settings.update_name', { name });
  useLayoutEffect(() => {
    if (!scope) return;
    const controller = new AbortController();
    void updateHarness(scope, harness).then(({ updateId }) => {
      if (controller.signal.aborted) return;
      setUpdateId(updateId);
      return followHarnessUpdate(scope, updateId, controller.signal, ({ machines, serverTime }) => {
        setMachines(machines);
        setOffset(serverTime && timestampMs(serverTime) - performance.now());
      });
    }).catch((failure) => {
      if (!controller.signal.aborted && scope.isCurrent()) setError(reason(failure));
    });
    return () => controller.abort();
  }, [scope, harness]);

  const running = machines.filter(m => m.state === State.RUNNING);
  const now = offset === undefined ? undefined : offset + performance.now();
  useEffect(() => {
    if (!running.length || offset === undefined) return;
    const timer = setInterval(() => tick(n => n + 1), 1000);
    return () => clearInterval(timer);
  }, [running.length, offset]);

  const retry = async (runnerId: string) => {
    if (!scope) return;
    setError('');
    try { await retryHarnessUpdate(scope, updateId, runnerId); }
    catch (failure) { if (scope.isCurrent()) setError(reason(failure)); }
  };
  const count = machines.length;
  const updated = machines.filter(m => m.state === State.UPDATED).length;
  const errors = machines.filter(m => m.state === State.ERRORED).length;
  const done = count > 0 && updated === count;
  // Each machine contributes three equal steps. Only known progress counts toward the total.
  const active = running.reduce((sum, machine) =>
    sum + steps.reduce((total, step) => total + (stepPercent(machine, step) ?? 0), 0) / steps.length, 0);
  const solid = count ? updated * 100 / count : 0;
  return <Dialog title={title} size="harness-update" onClose={closeDialog} foot={
    <button type="button" class={cx('btn', done && 'primary')} onClick={closeDialog}>
      {t(done ? 'service.add_subscription.done' : 'ui.dialog.close')}
    </button>
  }>
    {error && <p role="alert" class="error-text">{error}</p>}
    {!count && !error && <p role="status">{t('harness_update.updating')}</p>}
    {count > 0 && <>
      <div class="hu-total">
        <div role="status" aria-live="polite">
          <strong>{t('harness_update.total', { updated, count })}</strong>
          {errors > 0 && <span class="error-text">{t('harness_update.errors', { count: errors })}</span>}
        </div>
        <div class="progress" role="progressbar" aria-label={title} aria-valuenow={Math.round(solid + active / count)}>
          <i style={{ width: solid + '%' }} />
          {active > 0 && <i class="active" style={{ width: active / count + '%' }} />}
        </div>
      </div>
      <ul class="hu-machines">
        {machines.map(machine => <MachineRow key={machine.runnerId} machine={machine} now={now} retry={() => retry(machine.runnerId)} />)}
      </ul>
    </>}
  </Dialog>;
}
