import { Code, ConnectError } from '@connectrpc/connect';
import { DiagnosticsService, DiagnosticComponent as Component, DiagnosticEvent as Event,
  type QueryDiagnosticsResponse } from '@lgtm/api/diagnostics';
import { useEffect, useState } from 'preact/hooks';
import { offers } from '../server/api';
import { captureSession, expireSession } from '../server/sync';
import { t } from '../texts';
import '../css/diagnostics.css';

export const diagnosticsOffered = () => offers(DiagnosticsService.typeName);

const labels = {
  [Event.CAPTURE_STARTED]: t('debug.started'),
  [Event.HEARTBEAT_RECEIVED]: t('debug.heartbeat'),
  [Event.REPORT_APPLIED]: t('debug.applied'),
  [Event.RUNNER_SAMPLE]: t('debug.sample'),
  [Event.REPLAY_HELD]: t('debug.held'),
  [Event.LOG]: t('debug.log'),
  [Event.UNSPECIFIED]: '',
};

export function Diagnostics() {
  const scope = captureSession();
  const [component, select] = useState(Component.SERVER);
  const [lastSeconds, period] = useState(300);
  const [runnerId, setRunner] = useState('');
  const [agentId, setAgent] = useState('');
  const [result, show] = useState<QueryDiagnosticsResponse>();
  const [failure, fail] = useState('');
  const [pending, setPending] = useState<boolean>();
  const busy = pending !== undefined;
  const [revision, refresh] = useState(0);
  function refused(error: unknown) {
    if (!scope || expireSession(scope, error)) return;
    show(undefined);
    fail(t(error instanceof ConnectError && error.code === Code.PermissionDenied ? 'debug.denied' : 'debug.failed'));
  }
  useEffect(() => {
    if (!scope || busy) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    let timer: number | undefined;
    async function read() {
      if (!scope || signal.aborted) return;
      try {
        const data = await scope.clients.diagnostics.queryDiagnostics({ component, lastSeconds, runnerId, agentId }, { signal });
        if (signal.aborted || !scope.isCurrent()) return;
        show(data);
        fail('');
        if (data.enabled) timer = window.setTimeout(read, 5000);
      } catch (error) {
        if (!signal.aborted && scope.isCurrent()) refused(error);
      }
    }
    void read();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [scope, component, lastSeconds, runnerId, agentId, revision, busy]);

  async function toggle(enabled: boolean) {
    if (!scope || busy) return;
    setPending(enabled);
    fail('');
    try {
      await scope.clients.diagnostics.setDiagnostics({ enabled }, { signal: scope.signal });
      const data = await scope.clients.diagnostics.queryDiagnostics({ component, lastSeconds, runnerId, agentId }, { signal: scope.signal });
      if (scope.isCurrent()) show(data);
    } catch (error) {
      if (scope.isCurrent()) refused(error);
    } finally {
      if (scope.isCurrent()) setPending(undefined);
    }
  }

  return <section class="diagnostics">
    <label><input type="checkbox" checked={pending ?? !!result?.enabled} disabled={!result || busy}
      onChange={(e) => void toggle(e.currentTarget.checked)} /> {t('debug.enable')}</label>
    <span>{t('debug.privacy')}</span>
    <div class="diagnostic-filters">
      <label>{t('debug.component')}<select class="select" disabled={busy} value={component} onChange={(e) => { show(undefined); select(Number(e.currentTarget.value)); }}>
        <option value={Component.SERVER}>{t('debug.server')}</option>
        <option value={Component.RUNNER}>{t('debug.runner')}</option>
      </select></label>
      <label>{t('debug.period')}<select class="select" disabled={busy} value={lastSeconds} onChange={(e) => { show(undefined); period(Number(e.currentTarget.value)); }}>
        <option value={60}>{t('debug.minute')}</option>
        <option value={300}>{t('debug.five')}</option>
        <option value={1800}>{t('debug.all')}</option>
      </select></label>
      <label>{t('debug.runner_id')}<input class="input" value={runnerId} maxLength={36} disabled={busy}
        onInput={e => { show(undefined); setRunner(e.currentTarget.value.trim()); }} /></label>
      <label>{t('debug.agent_id')}<input class="input" value={agentId} maxLength={36} disabled={busy}
        onInput={e => { show(undefined); setAgent(e.currentTarget.value.trim()); }} /></label>
      <button class="btn" type="button" disabled={busy} onClick={() => refresh(revision + 1)}>{t('debug.refresh')}</button>
    </div>
    {failure && <p role="alert">{failure}</p>}
    {!!result?.dropped && <p role="status">{t('debug.dropped', { count: result.dropped })}</p>}
    {result?.enabled && (!result.records.length ? <p role="status">{t('debug.waiting')}</p> :
      <ol>{result.records.map((row) => <li>
        <time>{new Date(Number(row.unixMillis)).toLocaleTimeString()}</time>
        <strong>{row.log?.name || labels[row.event]}</strong>
        {row.log?.level && <span>{row.log.level}</span>}
        {row.log?.code && <code>{row.log.code}</code>}
        {row.log?.agentId && <code>{t('debug.agent_id')} {row.log.agentId}</code>}
        {row.log?.startId && <code>{t('debug.start_id')} {row.log.startId}</code>}
        {row.log?.commandId && <code>{t('debug.command_id')} {row.log.commandId}</code>}
        {!!row.log?.attempt && <span>{t('debug.attempt', { number: row.log.attempt })}</span>}
        {!!row.log?.item && <span>{t('debug.item', { number: row.log.item })}</span>}
        {row.log?.count !== undefined && <span>{t('debug.count', { count: row.log.count })}</span>}
        {row.log?.status !== undefined && <span>{t('debug.status', { number: row.log.status })}</span>}
        {row.log?.durationMs !== undefined && <span>{t('debug.duration', { ms: row.log.durationMs })}</span>}
        {row.log?.elapsedMs !== undefined && <span>{t('debug.elapsed', { ms: row.log.elapsedMs })}</span>}
        {row.log?.exitCode !== undefined && <span>{t('debug.exit', { number: row.log.exitCode })}</span>}
        {row.runnerId && <code>{t('debug.runner_id')} {row.runnerId}</code>}
        {row.eventNumber > 0n && <span>{t('debug.event', { number: row.eventNumber })}</span>}
        {row.goroutines > 0 && <span>{t('debug.threads', { count: row.goroutines })}</span>}
      </li>)}</ol>)}
  </section>;
}
