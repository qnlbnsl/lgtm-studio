// The requests to add a computer: the dialog after the sign-in, and the list on Machines.
import { useState } from 'preact/hooks';
import * as act from '../actions';
import { desktopSite } from '../desktop';
import { Icon } from '../lib';
import { approveComputer, cancelRequest, requestComputer } from '../server/invitations';
import * as server from '../server/sync';
import { t } from '../texts';
import type { ComputerRequest, DialogState, State } from '../types';
import { Dialog, registerDialog } from '../ui';
import { offeredName } from './add-runner';
import { ApprovalRoles, DEFAULT_ROLES, rolesChosen } from './tests';

type Props = { s: State };
const mine = (s: State, request: ComputerRequest) => desktopSite() === 'server' && !!s.computer?.hostKey && request.key === s.computer.hostKey;

/** One action at a time, with its failure as text. An answer for an earlier session changes nothing. */
function useAction() {
  const [busy, setBusy] = useState(false), [failed, setFailed] = useState('');
  const run = async (action: (scope: server.SessionScope) => Promise<string | void>, done?: () => void) => {
    const scope = server.captureSession();
    if (busy || !scope?.isCurrent()) return;
    setBusy(true); setFailed('');
    let failure: string | void;
    try { failure = await action(scope); } catch (e) { failure = server.reason(e); }
    if (!scope.isCurrent()) return;
    setBusy(false);
    if (failure) setFailed(failure); else done?.();
  };
  return { busy, failed, run };
}

function useApproval(s: State, request: ComputerRequest | undefined, done?: () => void) {
  const [typed, setTyped] = useState<string | null>(null), [roles, setRoles] = useState(DEFAULT_ROLES);
  const { busy, failed, run } = useAction();
  const text = typed ?? offeredName(request?.host ?? '');
  const name = text.trim();
  const taken = s.machines.some((m) => m.name.toLowerCase() === name.toLowerCase());
  const ready = !!request && !!name && !taken && !busy && rolesChosen(roles);
  return { text, name, taken, ready, busy, failed, roles, setTyped, setRoles,
    approve: () => { if (ready) void run((scope) => approveComputer(scope, request.id, name, roles), () => { act.toast(t('service.computers.added', { name })); done?.(); }); },
    cancel: () => { if (request) void run((scope) => cancelRequest(scope, request.id), done); } };
}

function AddComputer({ s, d }: Props & { d: DialogState }) {
  const request = s.requestsToAdd?.find((item) => item.open && mine(s, item));
  const form = useApproval(s, request, act.closeDialog);
  if (!request && !form.busy) return null;
  return <Dialog title={t('service.computers.add_this_computer')} onClose={act.closeDialog} onSubmit={form.approve} foot={<>
    <button type="button" class="btn" disabled={form.busy} onClick={form.cancel}>{t('service.computers.cancel')}</button>
    <button type="submit" class="btn primary" disabled={!form.ready}>{form.busy ? t('service.computers.adding') : t('service.computers.approve')}</button>
  </>}>
    <div class="field">
      <label for="computer-name">{t('service.pair_machine.name')}</label>
      <input id="computer-name" class="input" value={form.text} disabled={form.busy} onInput={(e) => form.setTyped(e.currentTarget.value)} autofocus />
    </div>
    <ApprovalRoles value={form.roles} onChange={form.setRoles} />
    {(form.failed || form.taken) && <p class="error" role="alert">{form.failed || t('service.pair_machine.a_machine_already_has_that_name')}</p>}
  </Dialog>;
}
registerDialog('add-computer', AddComputer);

function Request({ s, request }: Props & { request: ComputerRequest }) {
  const here = mine(s, request);
  const form = useApproval(s, request);
  const again = useAction();
  const failed = form.failed || again.failed || (here && request.open && form.taken && t('service.pair_machine.a_machine_already_has_that_name'));
  return <li class="svc-found" style="flex-wrap:wrap">
    <Icon name="monitor" size={16} />
    <div class="grow" style="min-width:160px;overflow-wrap:anywhere">
      <b>{request.host}</b>{here && <> <span class="badge outline">{t('service.machines.this_computer')}</span></>}
      <div class="muted" style="font-size:var(--text-sm)">{request.open ? t('service.machines.waiting_for_approval') : t('service.computers.canceled')}</div>
      {failed && <div class="error" role="alert">{failed}</div>}
    </div>
    {request.open ? <form class="row" style="gap:6px;flex-wrap:wrap" onSubmit={(e) => { e.preventDefault(); form.approve(); }}>
      {here && <>
        <input class="input" style="width:12em;max-width:100%" aria-label={t('service.machines.name_for_host', { host: request.host })} value={form.text} disabled={form.busy} onInput={(e) => form.setTyped(e.currentTarget.value)} />
        <ApprovalRoles value={form.roles} onChange={form.setRoles} />
        <button type="submit" class="btn primary" disabled={!form.ready}>{form.busy ? t('service.computers.adding') : t('service.computers.approve')}</button>
      </>}
      <button type="button" class="btn" disabled={form.busy} aria-label={t('service.computers.cancel_host', { host: request.host })} onClick={form.cancel}>{t('service.computers.cancel')}</button>
    </form> : here && <button type="button" class="btn" disabled={again.busy} onClick={() => void again.run(async (scope) => { await requestComputer(scope, true); })}>
      {t('service.computers.request_again')}
    </button>}
  </li>;
}

/** The computers whose request is open or canceled. */
export function ComputerRequests({ s, openOnly }: Props & { openOnly?: boolean }) {
  const requests = (s.requestsToAdd ?? []).filter((item) => item.open || !openOnly);
  if (!requests.length) return null;
  return <section class="svc-section" aria-labelledby="computer-requests" style="max-width:none">
    <div class="section-head"><h2 id="computer-requests">{t('service.computers.computers')}</h2></div>
    <ul style="display:grid;gap:6px;padding-top:6px">{requests.map((item) => <Request key={item.id} s={s} request={item} />)}</ul>
  </section>;
}
