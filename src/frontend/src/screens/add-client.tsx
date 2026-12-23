import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import * as act from '../actions';
import { Icon, MIN, href, store, update, useNow } from '../lib';
import { copyText } from '../secure-context';
import { isLoopbackHost } from '../server/address';
import { type ClientPlatform, enrollmentCommand, shellArgument, validClientAddress, validClientTls } from '../server/client-installer';
import * as server from '../server/sync';
import { t } from '../texts';
import type { DialogState, JoiningClient, State } from '../types';
import { Dialog } from '../ui';
import { ApprovalRoles, BOTH_ROLES, rolesChosen } from './tests';

type Props = { s: State; d: DialogState };
type Enrollment = Awaited<ReturnType<typeof server.getClientEnrollment>>;
type Invitation = { address: string; command: string; manual: boolean; local: boolean; sameHost: boolean };
const guide = 'https://github.com/qnlbnsl/lgtm-studio/releases/latest/download/server-setup.md';

export const offeredName = (host: string) => host.split('.')[0]!.replace(/^./, (c) => c.toUpperCase());

function Cancel() {
  return <button type="button" class="btn" onClick={act.closeDialog}>{t('service.pair_machine.cancel')}</button>;
}

// Keep the token out of the shell's arguments, variables and history. Only the client reads it.
// Restore terminal echo even when the join fails or the user interrupts it.
function manualCommand(address: string) {
  const join = 'set -e; saved=$(stty -g); trap \'stty "$saved"\' EXIT; stty -echo; printf "Paste invitation and press Enter: "; ~/.local/bin/lgtm-client join "$1" -';
  return 'mkdir -p ~/.local/bin && go build -o ~/.local/bin/lgtm-client ./src/runner/cmd/lgtm-client' +
    ' && bash -c ' + shellArgument(join) + ' join ' + shellArgument(address) + ' && ~/.local/bin/lgtm-client run';
}

// A local listener can supply its certificate only once it is running. The manual
// client authenticates the same public key through the private invitation.
function clientCommand(info: Enrollment, address: string, platform: ClientPlatform) {
  if (info.local && (info.activeAddress !== address || !info.addresses.includes(address)
    || !address.startsWith('https://') || !validClientTls(info))) return '';
  if (!info.installerSha256) return manualCommand(address);
  const tls = info.local ? { certificatePem: info.certificatePem, publicKeyPin: info.publicKeyPin } : undefined;
  return enrollmentCommand(address, info.installerSha256, platform, tls);
}

function SetupGuide({ here }: { here: boolean }) {
  return <div class="field">
    <b>{t('service.add_client.dedicated')}</b>
    <p class="muted">{here ? t('service.add_client.stack_here') : t('service.add_client.stack_elsewhere')}</p>
    <a class="link" href={guide} target="_blank" rel="noopener noreferrer">{t('service.add_client.guide')}</a>
  </div>;
}

export function AddClient({ s, d }: Props) {
  // A replacement dialog can have the same type. Its decisions and invitation belong to it alone.
  const scope = server.captureSession();
  const active = useRef({ d, scope, key: 0 });
  if (active.current.d !== d || active.current.scope !== scope) active.current = { d, scope, key: active.current.key + 1 };
  if (!scope) return null;
  return s.server.sample
    ? <Invite key={active.current.key} s={s} d={d} scope={scope} />
    : <ChooseServer key={active.current.key} s={s} d={d} scope={scope} />;
}

type SessionProps = Props & { scope: server.SessionScope };

function ChooseServer({ s, d, scope }: SessionProps) {
  const [info, setInfo] = useState<Enrollment>();
  const [step, setStep] = useState<'host' | 'here' | 'other' | 'address' | 'sameHost' | 'disable'>('host');
  const [chosenAddress, setAddress] = useState('');
  const [platform, setPlatform] = useState<ClientPlatform>('linux-amd64');
  const [failed, setFailed] = useState('');
  const [busy, setBusy] = useState(false);
  const [invite, setInvite] = useState<Invitation>();
  const current = () => scope.isCurrent() && store.state.dialog === d;
  const load = async () => {
    setFailed(''); setInfo(undefined); setInvite(undefined); setStep('host');
    try {
      const result = await server.getClientEnrollment(scope);
      if (!current()) return;
      setInfo(result);
      setStep(result.local ? 'host' : 'address');
      setAddress(result.activeAddress || result.configuredAddress || result.addresses[0] || '');
    } catch (e) {
      if (current()) setFailed(server.reason(e));
    }
  };
  useLayoutEffect(() => { void load(); }, []);

  if (invite) return <Invite s={s} d={d} scope={scope} invite={invite} retry={load} />;

  const saved = info?.activeAddress || info?.configuredAddress;
  const sameHost = step === 'sameHost';
  const addressing = step === 'address' || sameHost;
  const addresses = sameHost && info?.hostAddress ? [info.hostAddress] : info?.addresses ?? [];
  const address = sameHost ? info?.hostAddress ?? '' : chosenAddress;
  const selectable = !!address && addresses.includes(address);
  const valid = selectable && validClientAddress(address) && isLoopbackHost(new URL(address).hostname) === sameHost
    && (!info?.local || address.startsWith('https://'));
  const manual = !info?.installerSha256;
  const enable = info?.local && !info.activeAddress;
  const command = info && valid && !enable ? clientCommand(info, address, platform) : '';
  const ready = enable ? valid && (manual || /^[a-f0-9]{64}$/.test(info.installerSha256)) : !!command;
  const confirm = async () => {
    if (!current() || !info || busy || !ready) return;
    setBusy(true); setFailed('');
    try {
      let line = command;
      if (enable) {
        await server.setClientAccess(scope, address);
        if (!current()) return;
        // Never reuse a pre-enable offer or switch interfaces if another window changed access.
        const active = await server.getClientEnrollment(scope).catch(() => null);
        if (!current()) return;
        if (!active?.local || active.activeAddress !== address || !active.addresses.includes(address)) {
          setInfo(undefined);
          setFailed(t('service.add_client.check_access'));
          return;
        }
        setInfo(active);
        if (!!info.installerSha256 !== !!active.installerSha256) {
          setFailed(t('service.add_client.installer_changed'));
          return;
        }
        line = clientCommand(active, address, platform);
      }
      if (current() && line) setInvite({ address, command: line, manual, local: info.local, sameHost });
    } catch (e) {
      if (current()) setFailed(server.reason(e));
    } finally {
      if (current()) setBusy(false);
    }
  };
  const disable = async () => {
    if (!current() || busy || !info?.local || !saved) return;
    setBusy(true); setFailed('');
    try {
      await server.setClientAccess(scope, '');
      if (current()) { act.closeDialog(); act.toast(t('service.add_client.disabled')); }
    } catch (e) {
      if (current()) { setFailed(server.reason(e)); setBusy(false); }
    }
  };
  const other = <button type="button" class="btn" onClick={() => setStep('other')} disabled={busy}>{info?.local ? t('service.add_client.other') : t('service.add_client.different_server')}</button>;
  const hasBack = info && step !== (info.local ? 'host' : 'address');
  const canConfirm = info && addressing && ready;
  return <Dialog title={t('service.pair_machine.add_a_machine')} onClose={act.closeDialog} closeOnNavigation foot={<>
    {hasBack &&
      <button type="button" class="btn ghost" disabled={busy} onClick={() => {
        setFailed(''); setStep(!info.local ? 'address' : step === 'address' ? 'here' : 'host');
      }}>{t('service.add_client.back')}</button>}
    <span class="grow" />
    {!(hasBack && (canConfirm || step === 'disable')) && <Cancel />}
    {step === 'disable' && <button type="button" class="btn danger" disabled={busy} onClick={disable}>{t('service.add_client.disconnect')}</button>}
    {canConfirm && <button type="button" class="btn primary" disabled={busy} onClick={confirm}>
      {enable ? t('service.add_client.enable') : t('service.add_client.confirm')}
    </button>}
  </>}>
    {!info && !failed && <p role="status">{t('service.add_client.loading')}</p>}
    {info?.local && step === 'host' && <>
      <b>{t('service.add_client.host')}</b>
      <button type="button" class="btn primary" onClick={() => setStep('here')}>{t('service.add_client.here')}</button>
      {other}
    </>}
    {info?.local && step === 'here' && <>
      <div class="field">
        <b>{t('service.add_client.existing')}</b>
        <p class="muted">{t('service.add_client.local')}</p>
        <button type="button" class="btn primary" onClick={() => setStep('address')}>{t('service.add_client.keep')}</button>
      </div>
      <SetupGuide here />
    </>}
    {step === 'other' && <>
      <div class="field">
        <b>{t('service.add_client.connect')}</b>
        <p class="muted">{t('service.add_client.separate')}</p>
        {s.server.fixed ? <p>{t('service.add_client.fixed')}</p>
          : <button type="button" class="btn primary" onClick={() => { act.closeDialog(); server.changeServer(); }}>{t('service.add_client.choose')}</button>}
      </div>
      <SetupGuide here={false} />
    </>}
    {info && addressing && <>
      {info.local ? <p>{t('service.add_client.exposure')}</p> : <b>{sameHost ? t('service.add_client.on_host') : t('service.add_client.current')}</b>}
      {selectable ? <>
        <div class="field" style="min-width:0">
          <label for="client-address">{t('service.add_client.address')}</label>
          <select id="client-address" class="select mono" style="width:100%" value={address} disabled={sameHost || !!saved || busy}
            onChange={(e) => setAddress(e.currentTarget.value)}>
            {addresses.map((a) => <option key={a} value={a}>{a}</option>)}
          </select>
          <p class="muted">{sameHost ? t('service.add_client.host_only') : t('service.add_client.reachable')}</p>
          {!info.local && !sameHost && address.startsWith('http:') && <p class="warn-text">{t('service.add_client.http')}</p>}
        </div>
        {!manual && <div class="field">
          <label for="client-platform">{t('service.add_client.platform')}</label>
          <select id="client-platform" class="select" value={platform} disabled={busy}
            onChange={(e) => setPlatform(e.currentTarget.value as ClientPlatform)}>
            <option value="linux-amd64">{t('service.add_client.amd64')}</option>
            <option value="linux-arm64">{t('service.add_client.arm64')}</option>
            <option value="darwin-arm64">{t('service.add_client.mac')}</option>
          </select>
        </div>}
        {manual && <p class="muted">{t('service.add_client.manual')}</p>}
        {!ready && <p role="alert">{info.local ? t('service.add_client.invalid_local') : t('service.add_client.invalid')}</p>}
      </> : info.local ? <p class="warn-text">{t('service.add_client.no_local')}</p>
        : <a class="link" href={href('/settings?section=remote')}>{t('service.add_client.no_remote')}</a>}
      {!info.local && !sameHost && info.hostAddress && <button type="button" class="btn" disabled={busy} onClick={() => setStep('sameHost')}>
        {t('service.add_client.on_host')}
      </button>}
      {!info.local && !sameHost && other}
    </>}
    {info?.local && saved && step !== 'other' && <div class="field" style="overflow-wrap:anywhere">
      <p>{info.activeAddress ? t('service.add_client.enabled', { address: saved }) : t('service.add_client.inactive', { address: saved })}</p>
      {step === 'disable' ? <p class="warn-text">{t('service.add_client.warning')}</p>
        : <button type="button" class="btn danger" disabled={busy} onClick={() => setStep('disable')}>{t('service.add_client.disable')}</button>}
    </div>}
    {failed && <p role="alert" class="error">{failed}</p>}
    {(failed || (addressing && !ready)) && <button type="button" class="btn" disabled={busy} onClick={load}>{t('service.add_client.refresh')}</button>}
  </Dialog>;
}

function Invite({ s, d, scope, invite, retry }: SessionProps & { invite?: Invitation; retry?: () => void }) {
  const [token, setToken] = useState<Pick<server.ClientToken, 'id' | 'expiresAt'>>();
  const secret = useRef('');
  const [failed, setFailed] = useState('');
  const [notice, setNotice] = useState('');
  const now = useNow(1000);
  const current = () => scope.isCurrent() && store.state.dialog === d;
  useLayoutEffect(() => {
    let closed = false;
    let id = '';
    void server.createClientToken(scope, invite?.address ?? '', invite?.sameHost).then((reply) => {
      if (!scope.isCurrent()) return;
      if (closed || !current() || !reply.id || !reply.secret || (invite && invite.address !== reply.address)) {
        if (reply.id) void server.revokeClientToken(scope, reply.id);
        if (!closed && current()) setFailed(t('service.add_client.changed'));
        return;
      }
      id = reply.id;
      if (invite && reply.expiresAt > Date.now()) secret.current = reply.secret;
      setToken({ id, expiresAt: reply.expiresAt });
    }, () => { if (!closed && current()) setFailed(t('service.add_client.create_failed')); });
    return () => {
      closed = true;
      secret.current = '';
      if (id && scope.isCurrent()) void server.revokeClientToken(scope, id);
    };
  }, [d, scope, invite]);
  const found = token && s.joining.find((j) => j.tokenId === token.id);
  const left = token ? Math.max(0, token.expiresAt - now) : 0;
  useLayoutEffect(() => {
    if (found || !left) secret.current = '';
  }, [found, left]);
  if (found) return <Approve s={s} d={d} scope={scope} found={found} />;
  const copy = async (text: string) => {
    if (!current() || !text || !token || token.expiresAt <= Date.now()) return;
    try {
      await copyText(text);
      setNotice(text === invite?.command ? t('service.add_client.command_copied') : t('service.add_client.invitation_copied'));
    } catch { setNotice(t('service.add_client.copy_failed')); }
  };
  const ended = token && (!left || (invite && !secret.current));
  return <Dialog title={t('service.pair_machine.add_a_machine')} onClose={act.closeDialog} closeOnNavigation foot={<>
    {token && !ended && <span class="why">{t('service.pair_machine.the_code_works_once_and_expires', {
      mm: Math.floor(left / MIN), pad_start: String(Math.floor((left % MIN) / 1000)).padStart(2, '0'),
    })}</span>}
    <Cancel />
  </>}>
    {invite?.sameHost && <p class="warn-text">{t('service.add_client.host_only')}</p>}
    {invite?.local && <p class="muted" style="overflow-wrap:anywhere">{t('service.add_client.remains', { address: invite.address })}</p>}
    {failed || ended ? <>
      <p role="alert">{failed || t('service.add_client.ended')}</p>
      {retry && <button type="button" class="btn" onClick={retry}>{t('service.add_client.refresh')}</button>}
    </> : !token ? <p role="status">{t('service.add_client.creating')}</p>
      : !invite ? <p role="status">{t('service.add_client.sample')}</p>
        : <ol class="svc-steps" style="min-width:0">
          <li class="now">
            <span class="n">1</span>
            <div>
              <b>{invite.manual ? t('service.add_client.build') : t('service.add_client.install')}</b>
              <div class="svc-cmd">
                <code class="mono">{invite.command}</code>
                <button type="button" class="icon-btn sm" aria-label={t('service.command.copy_the_command')} onClick={() => copy(invite.command)}>
                  <Icon name="copy" size={13} />
                </button>
              </div>
            </div>
          </li>
          <li class="now">
            <span class="n">2</span>
            <div>
              <b>{t('service.add_client.prompt')}</b>
              <p class="muted">{t('service.add_client.private')}</p>
              <button type="button" class="btn" onClick={() => copy(secret.current)}>{t('service.add_client.copy')}</button>
              <span role="status">{notice}</span>
            </div>
          </li>
          <li>
            <span class="n">3</span>
            <div>
              <b>{t('service.pair_machine.confirm_the_machine_here')}</b>
              <p>{t('service.pair_machine.waiting_for_a_machine_to_use')}</p>
            </div>
          </li>
        </ol>}
  </Dialog>;
}

function Approve({ s, d, scope, found }: SessionProps & { found: JoiningClient }) {
  const [failed, setFailed] = useState('');
  const [typed, setTyped] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [roles, setRoles] = useState(BOTH_ROLES);
  const name = typed ?? offeredName(found.host);
  const taken = s.machines.some((m) => m.name.toLowerCase() === name.trim().toLowerCase());
  const confirm = () => {
    if (!name.trim() || taken || busy || !rolesChosen(roles)) return;
    const current = () => scope.isCurrent() && store.state.dialog === d;
    if (!current()) return;
    setBusy(true);
    server.approveClient(scope, found.id, name.trim(), roles).then(() => {
      if (!current()) return;
      const { machines, joining, server: selected } = store.state;
      const watched = machines.some((m) => m.id === found.id);
      if (selected.repositoryMode && !watched && !joining.some((j) => j.id === found.id)) { act.closeDialog(); return; }
      update((st) => { st.expanded['machine:' + found.id] = true; });
      act.closeDialog(); act.toast(t('service.pair_machine.paired', { name: name.trim() }));
    }, (e) => { if (current()) { setBusy(false); setFailed(server.reason(e)); } });
  };
  return <Dialog title={t('service.pair_machine.add_a_machine')} onClose={act.closeDialog} onSubmit={confirm} closeOnNavigation foot={<>
    <Cancel />
    <button type="submit" class="btn primary" disabled={!name.trim() || taken || busy || !rolesChosen(roles)}>
      {name.trim() ? t('service.pair_machine.confirm_name', { name: name.trim() }) : t('service.pair_machine.confirm_machine')}
    </button>
  </>}>
    <div class="svc-found">
      <Icon name="server" size={16} />
      <div class="grow" style="overflow-wrap:anywhere">
        <b>{found.host}</b>
        <span class="muted">{' ' + t('service.pair_machine.wants_to_connect')}</span>
        <div class="mono muted" style="font-size:var(--text-sm)">{t('service.pair_machine.facts', {
          address: found.address, os: found.os, cores: found.cores, ram: found.ram,
        })}</div>
      </div>
      <span class="badge success">{t('service.pair_machine.code_matched')}</span>
    </div>
    <div class="field">
      <label for="pair-name">{t('service.pair_machine.name')}</label>
      <input id="pair-name" class="input" value={name} onInput={(e) => setTyped(e.currentTarget.value)} autofocus />
    </div>
    <ApprovalRoles value={roles} onChange={setRoles} />
    <p class="muted">{failed || (taken ? t('service.pair_machine.a_machine_already_has_that_name') : t('service.pair_machine.confirm_only_a_machine_you_started'))}</p>
  </Dialog>;
}
