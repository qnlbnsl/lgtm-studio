import { hasModelDraft, discardModelDraft } from '../server/model-defaults';
import { ModelsPage } from './model-defaults';
// The login page and the guided first run. LGTM Studio has one user and one password,
// so there is no user name, no account and no pairing here.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { Icon, cx, go, FRAMED } from '../lib';
import * as act from '../actions';
import { AddonsStep } from './addons-step';
import { ServerAgents, serverAgents } from './agents-step';
import { runsAgents } from '../server/tests';
import { isLoopbackHost } from '../server/address';
import { captureSession, changeServer } from '../server/sync';
import { useSignIns } from '../signins';
import { defaultFolderMachine } from '../server/folders';
import { openRepositoryChat } from '../repository-chat';
import { saveServiceSettings, serviceSettings, settingsOffered } from '../server/settings';
import type { ComponentChildren, TargetedEvent } from 'preact';
import type { Machine, State } from '../types';
import { t } from '../texts';
import {
  DoneList, Guided, RepositoriesStep, Welcome, addLabel, doneTitle, readyRepository, useAdding, useGuidedSteps, usePicker,
  type GuidedStep, type Picker,
} from './setup';
import { welcomePassed } from '../welcome';

interface ScreenProps { s: State }
// `null!` keeps a null the source passes where the attribute types want undefined. Preact 11
// writes title={null} as an empty attribute and leaves title={undefined} out, so the value stays.

function Brand({ sub }: { sub?: string }) {
  return <div class="auth-brand"><span class="auth-mark">{t('auth.brand.lg')}</span><div><h1>{t('auth.brand.lgtm_studio')}</h1>{sub && <p>{sub}</p>}</div></div>;
}
function Spinner({ size = 14 }: { size?: number }) { return <Icon name="loader-circle" size={size} class="auth-spin" />; }

// ---- login --------------------------------------------------------------------
/** The page the owner was on when the sign-in screen took its place, or Home from the sign-in address (issue 1675). */
function returnAddress(): string {
  const here = location.hash.slice(1);
  return here && here !== '/' && !/^\/login(?:[/?]|$)/.test(here) ? here : '/home';
}
export function Login({ s }: ScreenProps) {
  const status = s.session.status; // out | rejected | expired | unavailable | in
  const [pw, setPw] = useState('');
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [caps, setCaps] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  // A signed-out page knows no machine. It names the server it is connected to.
  const address = s.server.label;
  const down = status === 'unavailable';
  const blocked = down;
  // A screen drawn inside a frame is a picture: taking the focus there would scroll the page around it.
  useEffect(() => { if (!blocked && !FRAMED) field.current?.focus(); }, [status, blocked]);

  const submit = (e: SubmitEvent) => {
    e.preventDefault();
    if (blocked || busy || !pw) return;
    setBusy(true);
    act.signIn(pw, () => go(s.session.firstRun ? '/setup' : returnAddress())).then((next) => {
      setBusy(false);
      if (next === 'rejected') setPw('');
    });
  };
  const retry = () => { setRetrying(true); act.retryService().then(() => setRetrying(false)); };
  const typed = (e: TargetedEvent<HTMLInputElement>) => { setPw(e.currentTarget.value); if (status === 'rejected') act.setSession('out'); };
  const error = status === 'rejected' ? t('auth.login.that_password_is_wrong_nothing_was') : null;

  return <main class="auth">
    <div class="auth-card">
      <Brand sub={undefined} />
      {status === 'logout-unconfirmed' && <div class="callout error" role="alert">
        <span>
          <b>{t('auth.login.session_revocation_was_not_confirmed')}</b>
          {(" " + t('auth.login.records_were_removed_from_this_browser'))}
        </span>
      </div>}
      {status === 'expired' && <div class="callout info" role="status">
        <Icon name="clock" size={14} />
        <span>
          {t('auth.login.you_were_signed_out_because_the')}
        </span>
      </div>}
      {down && <div class="callout error" role="alert">
        <Icon name="wifi-off" size={14} />
        <span class="grow">
          <b>{t('auth.login.the_service_is_not_answering')}</b>
          {<>{" "}{t('auth.login.this_page_could_not_reach_address', { address: <span class="mono">{address}</span> })}</>}
        </span>
      </div>}
      <form class="auth-form" onSubmit={submit} novalidate>
        <div class="field">
          <label for="login-password">{t('auth.login.password')}</label>
          <div class="auth-pass">
            <input ref={field} id="login-password" class={cx('input lg', error && 'invalid')} type={(show ? 'text' : 'password') as 'text'} value={pw} autocomplete="current-password" aria-invalid={!!error} aria-describedby="login-note" disabled={blocked || busy} onInput={typed} onKeyUp={(e) => setCaps(!!e.getModifierState?.('CapsLock'))} />
            <button type="button" class="icon-btn" aria-label={show ? t('auth.login.hide_the_password') : t('auth.login.show_the_password')} aria-pressed={show} disabled={blocked} onClick={() => { setShow(!show); field.current?.focus(); }}>
              <Icon name={show ? 'eye-off' : 'eye'} size={15} />
            </button>
          </div>
          <span id="login-note" class={error ? 'error' : 'hint'} role={error ? 'alert' : null!}>
            {error || (caps ? <span class="warn-text">{t('auth.login.caps_lock_is_on')}</span> : false)}
          </span>
        </div>
        {down
          ? <button type="button" class="btn lg block" disabled={retrying} onClick={retry}>
            {retrying ? <><Spinner /><span>{t('auth.login.trying')}</span></> : <><Icon name="refresh-cw" size={14} /><span>{t('auth.login.try_again')}</span></>}
          </button>
          : <button type="submit" class="btn primary lg block" disabled={blocked || busy || !pw}>
            {busy ? <><Spinner /><span>{t('auth.login.signing_in')}</span></> : <span>{t('auth.login.sign_in')}</span>}
          </button>}
      </form>
      {!s.server.fixed && window.studioBrowser && isLoopbackHost(location.hostname) && <>
        <button type="button" class="btn block" onClick={changeServer}>{t('auth.login.switch_between_personal_and_connect')}</button>
        {s.server.address === '/' && <p class="muted">{t('auth.login.to_reopen_personal_choose_sign_in')}</p>}
      </>}
      <div class="auth-foot">
        <span class="auth-conn">
          <i class={cx('dot', down ? 'failed' : 'working')} />
          {down ? t('auth.login.service_unreachable') : t('auth.login.service_reachable')}
        </span>
        {s.server.fixed ? <span class="mono">{address}</span>
          : <button type="button" class="link mono" aria-label={t('auth.login.change_the_server_it_is_address', { address })} data-tip={t('auth.login.change_server')} onClick={changeServer}>{address}</button>}
      </div>
    </div>
  </main>;
}

// ---- first run ------------------------------------------------------------------
const firstStep = (): GuidedStep => welcomePassed() ? 'agents' : 'welcome';

export function FirstRun({ s }: ScreenProps) {
  return <ServerFirstRun s={s} />;
}

/** The foot of the repository step: Back, Skip for now, and the button that adds every pick. */
function repositoriesFoot(p: Picker, { back, skip, add }: { back: () => void; skip: () => void; add: () => void }) {
  const count = p.picked.size + (p.link.trim() ? 1 : 0);
  const blocked = !!p.link.trim() && !!p.nameError;
  return <>
    <button type="button" class="btn ghost" onClick={back}><Icon name="arrow-left" size={14} /><span>{t('auth.first_run.back')}</span></button>
    <span class="grow" />
    {blocked && p.tab !== 'link' && <span class="gs-why error-text">{t('setup.repositories.fix_name')}</span>}
    <button type="button" class="btn ghost" onClick={skip}>{t('auth.first_run.skip_for_now')}</button>
    <button type="button" class="btn primary" disabled={!count || blocked} onClick={add}>{addLabel(count)}</button>
  </>;
}

/** The foot of the add-on step. Continue and Skip for now both go on, so no add-on is ever needed to finish. */
function addonsFoot({ back, next, locked }: { back: () => void; next: () => void; locked: boolean }) {
  return <>
    <button type="button" class="btn ghost" disabled={locked} onClick={back}><Icon name="arrow-left" size={14} /><span>{t('auth.first_run.back')}</span></button>
    <span class="grow" />
    <button type="button" class="btn ghost" onClick={next}>{t('auth.first_run.skip_for_now')}</button>
    <button type="button" class="btn primary" onClick={next}>{t('auth.first_run.continue')}</button>
  </>;
}

function doneStep(adding: ReturnType<typeof useAdding>, machine: Machine | undefined,
  back: () => void, finish: (repositoryId?: string) => void, working = false) {
  const ready = adding.rows.filter(readyRepository);
  const single = ready.length === 1 ? ready[0] : undefined;
  return {
    body: <>
      <h1 class="gs-title" aria-live="polite">{doneTitle(adding.rows, adding.running)}</h1>
      <DoneList rows={adding.rows} machine={machine} onTalk={ready.length > 1 ? finish : undefined} working={working} />
    </>,
    foot: <>
      {!adding.running && <button type="button" class="btn ghost" disabled={working} onClick={back}>
        <Icon name="arrow-left" size={14} />{ready.length ? t('auth.first_run.back') : t('setup.repositories.add')}
      </button>}
      <span class="grow" />
      <button type="button" class="btn ghost" disabled={working} onClick={() => finish()}>{t('setup.done.open_home')}</button>
      {single && <button type="button" class="btn primary" disabled={working} onClick={() => finish(single.repositoryId)}>
        {t('setup.done.talk')}
      </button>}
    </>,
  };
}


// ---- the first run on a server (sprint E of the rest of the website) ------------------------------------------------
// The first run opens on a server with no repository whose first run is not done. The agent step is part 6's sign-ins.
/** True when the server keeps the mark of the first run and the run is not done. Undefined until the settings arrive. */
export function serverFirstRunPending(): boolean | undefined {
  if (!settingsOffered()) return false;
  const record = serviceSettings();
  return record ? !record.settings.firstRunDone : undefined;
}

/** True when a server opens the first run: it has no repository, and its first run is not done. */
export const serverFirstRunOpens = (s: State): boolean => s.repos.length === 0 && serverFirstRunPending() === true;

// Restore navigation only within this history entry and server. Device codes,
// repository selections and in-flight operations never go into browser history.
function setupPlace(server?: string) {
  const place = history.state?.studioSetup;
  if (!server || place?.server !== server) return;
  const step: GuidedStep | undefined = ['agents', 'models', 'repositories', 'addons'].includes(place.step) ? place.step : undefined;
  const tab: Picker['tab'] = place.tab === 'github' || place.tab === 'link' ? place.tab : 'folders';
  const machine = typeof place.machine === 'string' ? place.machine : '';
  const reach = Number.isInteger(place.reach) && place.reach >= 0 && place.reach <= 3 ? place.reach : 0;
  return { step, tab, machine, reach };
}

function ServerFirstRun({ s }: ScreenProps) {
  const [scope] = useState(captureSession);
  // A fixed server already authenticated this tab. Asking it to connect again
  // discards that selection and leaves no editable address on the retry page.
  const [place] = useState(() => setupPlace(scope?.url));
  const { step, reach, to } = useGuidedSteps(() => place?.step ?? (s.server.fixed ? 'agents' : firstStep()), place?.reach);
  const [tried, setTried] = useState(false);
  const signIns = useSignIns(scope).rows;
  // A harness is ready when a server sign-in works, or its description names a login Studio can use.
  const connected = serverAgents(s, scope, signIns).ready;
  const move = (next: GuidedStep) => { setTried(false); to(next); };

  // The machine of the repository step.
  const allowedMachines = s.machines.filter(runsAgents);
  const [chosenMachine, setChosenMachine] = useState(place?.machine ?? '');
  const runnerId = allowedMachines.some((m) => m.id === chosenMachine) ? chosenMachine : defaultFolderMachine(allowedMachines);
  useEffect(() => { if (runnerId !== chosenMachine) setChosenMachine(runnerId); }, [runnerId, chosenMachine]);
  const machine = s.machines.find((m) => m.id === runnerId);
  // Match the server's default clone root when no parent folder is requested.
  const workspace = serviceSettings()?.settings.workspaceFolder || machine?.workspace || '~/studio-test';
  const picker = usePicker({ s, scope, machine, workspace, active: step === 'repositories', initialTab: place?.tab });
  useLayoutEffect(() => {
    if (!scope?.isCurrent()) return;
    // The final summary depends on the current batch of imports. After a
    // reload, show the repository list instead of an empty summary.
    const studioSetup = { server: scope.url, step: step === 'done' ? 'repositories' : step,
      reach: Math.min(reach, 3), tab: picker.tab, machine: runnerId };
    try { history.replaceState({ ...history.state, studioSetup }, ''); } catch { /* Setup still works without history. */ }
  }, [scope, step, reach, picker.tab, runnerId]);
  const adding = useAdding({ s, scope, machine, workspace });
  const [working, setWorking] = useState(false);
  const finish = async (repositoryId?: string) => {
    if (working || !scope?.isCurrent()) return;
    if (hasModelDraft(scope)) { if (!confirm(t('auth.server_first_run.discard_unsaved_model_choices_and_skip'))) return; discardModelDraft(scope); }
    setWorking(true);
    try {
      if (settingsOffered()) {
        const saved = await saveServiceSettings((next) => { next.firstRunDone = true; });
        if (!scope.isCurrent()) return;
        if (!saved.stored) { act.toast(saved.refused || t('setup.done.retry'), 'error'); return; }
      }
      if (repositoryId) openRepositoryChat(repositoryId);
      else go('/home');
    } finally {
      setWorking(false);
    }
  };

  if (step === 'welcome') return <Welcome s={s} onPersonal={() => move('agents')} />;
  let body: ComponentChildren, foot: ComponentChildren;
  if (step === 'agents') {
    body = <>
      <h1 class="gs-title">{t('setup.agents.title')}</h1>
      <p class="gs-lede">{t('setup.agents.lede')}</p>
      <ServerAgents s={s} />
      {tried && !connected.length && <p class="error-text auth-need" role="alert">{t('auth.first_run.no_harness_signed_in')}</p>}
    </>;
    foot = <>
      <button type="button" class="btn ghost" onClick={() => move('welcome')}><Icon name="arrow-left" size={14} /><span>{t('auth.first_run.back')}</span></button>
      <span class="grow" />
      {!connected.length && <button type="button" class="btn ghost" onClick={() => move('models')}>{t('auth.first_run.skip_for_now')}</button>}
      <button type="button" class="btn primary" onClick={() => { setTried(true); if (connected.length) move('models'); }}>{t('auth.first_run.continue')}</button>
    </>;
  } else if (step === 'models') {
    body = <ModelsPage s={s} onBack={() => move('agents')} onContinue={() => move('repositories')} />;
    foot = null;
  } else if (step === 'repositories') {
    const machines = allowedMachines.length > 1 && <div class="field gs-machine">
      <label for="setup-machine">{t('auth.first_run.machine')}</label>
      <select id="setup-machine" class="select" value={runnerId} onChange={(e) => setChosenMachine(e.currentTarget.value)}>
        {allowedMachines.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}{m.status !== 'online' ? ' ' + t('auth.server_first_run.offline') : ''}</option>)}
      </select>
    </div>;
    body = <RepositoriesStep s={s} p={picker} machine={machine} workspace={workspace} machines={machines} />;
    foot = repositoriesFoot(picker, {
      back: () => move('models'), skip: () => { adding.reset(); move('addons'); },
      add: () => { adding.add(picker.picks()); picker.clear(); move('addons'); },
    });
  } else if (step === 'addons') {
    body = <AddonsStep machine={machine} />;
    foot = addonsFoot({ back: () => move('repositories'), next: () => move('done'), locked: adding.running });
  } else {
    ({ body, foot } = doneStep(adding, machine, () => move('addons'), finish, working));
  }
  return <Guided step={step} reach={reach} onStep={move} wide={step === 'models'} locked={adding.running || working} onSkip={() => void finish()} skipping={working} foot={foot}>
    <div class="gs-step" key={step}>{body}</div>
  </Guided>;
}


// ---- the saved engine's first run ------------------------------------------------------------------


