// The login page and the three first-run pages. LGTM Studio has one user and one password,
// so there is no user name, no account and no pairing here.
import { useState, useEffect, useRef } from 'preact/hooks';
import { Icon, cx, update, go, href, parseRoute, live, refuse, FRAMED } from '../lib';
import { usableSubscription, HARNESSES, machineOf } from '../data';
import * as act from '../actions';
import { AddHarness, SUPPORTED } from './harness-catalog';
import { WaitingRepositoryFiles, agentFilesOffered } from '../agent-files';
import { WaitingMachines } from './service';
import { captureSession, changeServer } from '../server/sync';
import { FirstRunSignIns, SIGN_IN_STEP_HARNESSES, useSignIns, workingAnywhere } from '../signins';
import { emptyHarnessesText } from '../auth-copy';
import { create } from '@bufbuild/protobuf';
import type { FolderFacts } from '@lgtm/api/projects';
import { GitMessagesModelSchema, type ServiceSettings } from '@lgtm/api/settings';
import { expireSession, type SessionScope } from '../server/sync';
import { addRepository, defaultFolderMachine, folderFailure, folderIntent, folderRejected, inspectFolder, type FolderIntent } from '../server/folders';
import { createProject, projectIntent, type ProjectIntent } from '../server/agent-actions';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';
import { currentChoices } from '../server/agent-records';
import { saveServiceSettings, serviceSettings, settingsOffered } from '../server/settings';
import type { RunMode } from '@lgtm/api/harness_settings';
import { leadRunMode } from '../server/interactive';
import { useHarnessSettings } from '../server/harness-settings';
import { LeadRunModeField, realLeadChoiceOptions } from '../project-lead';
import { harnessName } from '../harnesses';
import { SAMPLE, serverUrl } from '../server/address';
import * as board from '../live/board';
import * as alertsLive from '../live/alerts';
import type { TargetedEvent } from 'preact';
import type { Loose, State } from '../types';
import { t } from '../texts';

interface ScreenProps { s: State }
// `null!` keeps a null the source passes where the attribute types want undefined. Preact 11
// writes title={null} as an empty attribute and leaves title={undefined} out, so the value stays.

const LOOPBACK = /^(localhost|127(\.\d+){3}|\[::1\])$/;
// The service accepts sign-in only over HTTPS or from the computer it runs on.
// The password travels from this page to the server, so both ends must be HTTPS or this computer.
// The sample inside the page sends nothing anywhere, so it is never blocked.
function insecureOrigin(s: State) {
  if (parseRoute().query.get('insecure') === '1') return true;
  const open = (protocol: string, hostname: string) => protocol !== 'https:' && !LOOPBACK.test(hostname);
  if (live.on) return open(location.protocol, location.hostname);
  if (s.server.address === SAMPLE) return false;
  if (open(location.protocol, location.hostname)) return true;
  try { const u = new URL(serverUrl(s.server.address)); return open(u.protocol, u.hostname); } catch { return false; }
}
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
  const insecure = insecureOrigin(s);
  // The live website knows no machine until it is signed in, so it names the page's own address.
  const master = s.machines.find((m) => m.role === 'master') || s.machines[0];
  // A signed-out page knows no machine. It names the server it is connected to.
  const address = live.on ? (master ? master.address : location.host) : s.server.label;
  const down = status === 'unavailable';
  const blocked = insecure || down;
  // A server with real agents keeps the outcome controls and its statements, without the inherited instructions.
  const plain = !!s.server.agentMode;
  // A screen drawn inside a frame is a picture: taking the focus there would scroll the page around it.
  useEffect(() => { if (!blocked && !FRAMED) field.current?.focus(); }, [status, blocked]);

  const submit = (e: SubmitEvent) => {
    e.preventDefault();
    if (blocked || busy || !pw) return;
    setBusy(true);
    act.signIn(pw, () => go(live.on ? alertsLive.afterSignIn(s.session.firstRun) : s.session.firstRun ? '/setup' : returnAddress())).then((next) => {
      setBusy(false);
      if (next === 'rejected') setPw('');
    });
  };
  const retry = () => { setRetrying(true); act.retryService().then(() => setRetrying(false)); };
  const typed = (e: TargetedEvent<HTMLInputElement>) => { setPw(e.currentTarget.value); if (status === 'rejected') act.setSession('out'); };
  const error = status === 'rejected' ? t('auth.login.that_password_is_wrong_nothing_was') : null;

  return <main class="auth">
    <div class="auth-card">
      <Brand sub={plain ? undefined : master ? t('auth.login.sign_in_to_the_service_on', { name: master.name }) : live.on ? t('auth.login.sign_in_to_the_service') : t('auth.login.sign_in_to_the_server')} />
      {status === 'logout-unconfirmed' && <div class="callout error" role="alert">
        <span>
          <b>{t('auth.login.session_revocation_was_not_confirmed')}</b>
          {(" " + t('auth.login.records_were_removed_from_this_browser'))}
          {live.on && (" " + t('auth.login.sign_in_and_try_logging_out'))}
        </span>
      </div>}
      {status === 'expired' && !insecure && <div class="callout info" role="status">
        <Icon name="clock" size={14} />
        <span>
          {t('auth.login.you_were_signed_out_because_the')}
          {!plain && (" " + t('auth.login.sign_in_again_and_you_return'))}
        </span>
      </div>}
      {down && !insecure && <div class="callout error" role="alert">
        <Icon name="wifi-off" size={14} />
        <span class="grow">
          <b>{t('auth.login.the_service_is_not_answering')}</b>
          {<>{" "}{t('auth.login.this_page_could_not_reach_address', { address: <span class="mono">{address}</span> })}</>}
          {!plain && <>{<>{" "}{t('auth.login.start_the_service_again_with_code', { code: <span class="mono">lgtm serve --detach</span> })}</>}</>}
        </span>
      </div>}
      {insecure && <div class="callout warn" role="alert">
        <Icon name="shield-alert" size={14} />
        <span>
          <b>{t('auth.login.this_page_is_not_on_a')}</b>
          {(" " + t('auth.login.lgtm_studio_accepts_the_password_only'))}
          {!plain && <>{<>{" "}{t('auth.login.open_the_https_address_or_forward', { code: <span class="mono">127.0.0.1</span> })}</>}</>}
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
            {error || (caps ? <span class="warn-text">{t('auth.login.caps_lock_is_on')}</span> : !plain && <>{t('auth.login.the_one_password_set_on_the', { code: <span class="mono">LGTM_WEB_PASSWORD</span> })}</>)}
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
      <div class="auth-foot">
        <span class="auth-conn">
          <i class={cx('dot', down ? 'failed' : insecure ? 'waiting' : 'working')} />
          {down ? t('auth.login.service_unreachable') : insecure ? t('auth.login.sign_in_is_blocked_on_this') : t('auth.login.service_reachable')}
        </span>
        {live.on || s.server.fixed ? <span class="mono">{insecure ? location.host : address}</span>
          : <button type="button" class="link mono" aria-label={t('auth.login.change_the_server_it_is_address', { address })} data-tip={t('auth.login.change_server')} onClick={changeServer}>{address}</button>}
      </div>
    </div>
  </main>;
}

// ---- first run ------------------------------------------------------------------
const STEPS = [t('auth.steps.harnesses'), t('auth.steps.repository'), t('auth.steps.first_project')];
const PLANS: Record<string, string> = { claude: t('auth.sample_plans.max'), codex: t('auth.sample_plans.pro') };
const CODES: Record<string, string> = { claude: 'WXKP-3QHD', codex: 'R7MN-42TC' };

function Steps({ step, go: goTo, reach, locked }: { step: number; go: (i: number) => unknown; reach: number; locked?: boolean }) {
  return <ol class="auth-steps" aria-label={t('auth.steps.setup_steps')}>
    {STEPS.map((label, i) => <li key={label} class={cx(i < step && 'done', i === step && 'now')} aria-current={i === step ? 'step' : undefined}>
      <button type="button" disabled={locked || i > reach} onClick={() => goTo(i)}>
        <span class="mark">{i < step ? <Icon name="check" size={11} /> : i + 1}</span>
        <span class="word">{label}</span>
      </button>
    </li>)}
  </ol>;
}

/** The result of checking a repository folder in the first run. */
interface PathCheck { error?: string; name?: string; repo?: string | null; branch?: string; remote?: string | null | undefined; commits?: string; path?: string }
function checkPath(raw: string, s: State): PathCheck {
  const path = raw.trim().replace(/\/+$/, '');
  if (!path) return { error: t('auth.check_path.enter_the_folder_that_holds_the') };
  if (!/^(~|\/)/.test(path)) return { error: t('auth.check_path.use_a_full_path_such_as') };
  const name = path.split('/').pop();
  if (!name || name === '~' || path.split('/').length < 3) return { error: t('auth.check_path.that_is_a_folder_of_projects') };
  if (/\s/.test(name)) return { error: t('auth.check_path.no_git_repository_was_found_there') };
  const known = s.repos.find((r) => Object.values(r.folders).includes(path)) || s.repos.find((r) => r.name === name);
  return known
    ? { name: known.name, repo: known.id, branch: known.main, remote: known.remote, commits: known.id === 'lgtm' ? '1,204' : '386', path }
    : { name, repo: null, branch: 'main', remote: null, commits: '57', path };
}

export function FirstRun({ s }: ScreenProps) {
  if (live.on) return <LiveFirstRun s={s} />;
  if (s.server.repositoryMode) return <ServerFirstRun s={s} />;
  const master = s.machines.find((m) => m.role === 'master') || s.machines[0];
  const [step, setStep] = useState(0);
  const [reach, setReach] = useState(0);
  const installing = (s.ui.installing as string | null) || null;
  const [signin, setSignin] = useState<Record<string, string>>({}); // harness -> 'waiting' | 'done'
  const [path, setPath] = useState(master.workspace + '/');
  const [checked, setChecked] = useState<PathCheck | null>(null); // result of the folder check
  const [checking, setChecking] = useState(false);
  const [gitModel, setGitModel] = useState(s.settings.gitModel || t('auth.model_names.haiku_5_5'));
  const [goal, setGoal] = useState('');
  const [tried, setTried] = useState(false);
  // A server that holds the sign-ins signs a harness in through its own dialog (stage 2, part 6).
  const serverSignIns = useSignIns(s.server.agentMode ? captureSession() : null).rows;
  const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
  useEffect(() => () => timers.current.forEach(clearTimeout), []);
  const later = (fn: () => void, ms: number) => timers.current.push(setTimeout(fn, ms));

  const to = (i: number) => { setTried(false); setStep(i); setReach((r) => Math.max(r, i)); };
  const antigravitySignedIn = s.subscriptions.some((account) => account.harness === 'antigravity' && account.enabled && account.signedIn);
  const connected = s.server.agentMode ? SIGN_IN_STEP_HARNESSES.filter((h) => workingAnywhere(s, serverSignIns, h))
    : [...Object.keys(signin).filter((h) => signin[h] === 'done'), ...(antigravitySignedIn ? ['antigravity'] : [])];
  const startSignin = (h: string) => {
    if (h === 'antigravity') {
      act.openDialog({ type: 'add-subscription', harness: h });
      return;
    }
    setSignin((v) => ({ ...v, [h]: 'waiting' }));
    later(() => setSignin((v) => (v[h] === 'waiting' ? { ...v, [h]: 'done' } : v)), 2600);
  };
  // A harness is in the list when its program is on this machine. "Add harness" installs one more.
  const detected: [string, { name: string; version?: string | null }][] = Object.entries(HARNESSES).filter(([id, h]) => h.installed && installing !== id);
  if (installing) detected.push([installing, { name: SUPPORTED[installing]!.name }]);
  const emptyHarnesses = emptyHarnessesText(detected.length);
  const cancelSignin = (h: string) => setSignin((v) => { const n = { ...v }; delete n[h]; return n; });

  // The folder is checked a moment after typing stops.
  useEffect(() => {
    if (step !== 1) return;
    setChecking(true); setChecked(null);
    const t = setTimeout(() => { setChecking(false); setChecked(checkPath(path, s)); }, 550);
    return () => clearTimeout(t);
  }, [path, step]);
  const found = checked && !checked.error ? checked : null;
  const suggestions = s.repos.filter((r) => r.folders[master.id]).map((r) => r.folders[master.id]);
  const goalError = !goal.trim() ? t('auth.first_run.write_the_goal') : null;

  const finish = () => {
    setTried(true);
    if (goalError || !found) return;
    const sub = s.subscriptions.find((x) => x.harness === connected[0] && usableSubscription(x)) || s.subscriptions[0];
    act.setSession('in');
    update((st) => { st.session.firstRun = false; st.settings.gitModel = gitModel; });
    act.createProject({ repo: found.repo!, newRepo: found.repo ? null : found.name, goal: goal.trim(), machine: master.id, subscription: sub!.id });
  };
  const next = (e?: SubmitEvent) => {
    e?.preventDefault();
    setTried(true);
    if (step === 0 && connected.length) to(1);
    else if (step === 1 && found) to(2);
    else if (step === 2) finish();
  };
  const skipAll = () => { act.setSession('in'); go('/home'); };

  let body;
  if (step === 0 && s.server.agentMode) {
    body = <FirstRunSignIns s={s} />;
  } else if (step === 0) {
    body = <>
      <h2>{t('auth.first_run.harnesses')}</h2>
      <ul class="auth-options auth-harnesses" aria-label={t('auth.first_run.detected_harnesses')}>
        {detected.map(([id, h]) => {
          const state = id === 'antigravity' && antigravitySignedIn ? 'done' : signin[id];
          return <li key={id} class={cx('auth-option', state === 'done' && 'done')}>
            <div class="auth-h">
              <span class="grow"><b>{h.name}</b>{installing === id ? <small>{t('auth.first_run.installing')}</small> : h.version && <small class="num">{t('auth.first_run.version', { version: h.version })}</small>}</span>
              {installing === id ? <Spinner />
                : state === 'done' ? <span class="success-text auth-ok"><Icon name="circle-check" size={14} />{PLANS[id] ? (" " + t('auth.first_run.signed_in_plans', { plans: PLANS[id] })) : (" " + t('auth.first_run.signed_in'))}</span>
                : state === 'waiting' ? <button type="button" class="btn sm ghost" onClick={() => cancelSignin(id)}>{t('auth.first_run.cancel')}</button>
                : <button type="button" class="btn sm" onClick={() => startSignin(id)}><Icon name="log-in" size={14} /><span>{t('auth.first_run.sign_in')}</span></button>}
            </div>
            {state === 'waiting' && <div class="auth-option-body">
              <p>{t('auth.first_run.a_sign_in_page_opened_in')}</p>
              <div class="auth-code" aria-label={t('auth.first_run.sign_in_code')}>{CODES[id] || 'K4TZ-9PLW'}</div>
              <div class="row" style="gap:8px"><Spinner /><span class="muted grow">{t('auth.first_run.waiting_for_you_to_approve')}</span></div>
            </div>}
          </li>;
        })}
        {emptyHarnesses && <li class="auth-h muted" data-empty>{emptyHarnesses}</li>}
      </ul>
      <div><AddHarness s={s} /></div>
      {tried && !connected.length && <p class="error-text auth-need" role="alert">{t('auth.first_run.sign_in_to_one_harness_to')}</p>}
    </>;
  } else if (step === 1) {
    body = <>
      <h2>{t('auth.first_run.add_a_repository')}</h2>
      <div class="field">
        <label for="setup-path">{t('auth.first_run.repository_folder_on_name', { name: master.name })}</label>
        <input id="setup-path" class={cx('input lg mono', tried && checked?.error && 'invalid')} value={path} spellcheck={false} autocapitalize="off" autocomplete="off" onInput={(e) => setPath(e.currentTarget.value)} autofocus />
        <div class="auth-check" aria-live="polite">
          {checking ? <><Spinner size={13} /><span class="muted">{t('auth.first_run.looking_in_the_folder')}</span></>
            : found ? <>
              <Icon name="circle-check" size={14} class="success-text" />
              <span>
                <b>{t('auth.first_run.git_repository_found')}</b>
                {found.remote ? <>{" "}{t('auth.first_run.branch_commits_remote', { branch: <span class="mono">{found.branch}</span>, commits: found.commits, remote: <span class="mono">{found.remote}</span> })}</> : <>{" "}{t('auth.first_run.branch_commits_no_remote', { branch: <span class="mono">{found.branch}</span>, commits: found.commits })}</>}
              </span>
            </>
            : checked?.error ? <>
              <Icon name="circle-alert" size={14} class={tried ? 'error-text' : 'faint'} />
              <span class={tried ? 'error-text' : 'muted'}>{checked.error}</span>
            </> : null}
        </div>
      </div>
      <div class="auth-suggest">
        <span class="label">{t('auth.first_run.found_in_workspace', { workspace: <span class="mono">{master.workspace}</span> })}</span>
        <ul>
          {suggestions.map((p) => <li key={p}>
          <button type="button" class={cx('auth-pick', path.replace(/\/+$/, '') === p && 'on')} onClick={() => setPath(p)}>
            <Icon name="folder-git-2" size={14} />
            <span class="mono truncate">{p}</span>
          </button>
        </li>)}
        </ul>
      </div>
    </>;
  } else {
    const harness = connected[0];
    const name = harness ? HARNESSES[harness]!.name : null;
    const plan = harness && PLANS[harness];
    const sub = name && plan ? t('auth.first_run.harness_and_plan', { name, plan }) : name;
    body = <>
      <h2>{t('auth.first_run.start_the_first_project')}</h2>
      <div class="field">
        <label for="setup-goal">{t('auth.first_run.goal')}</label>
        <textarea id="setup-goal" class={cx('textarea', tried && goalError && 'invalid')} rows={4} value={goal} placeholder={t('auth.first_run.make_a_mock_for_the_lgtm')} onInput={(e) => setGoal(e.currentTarget.value)} autofocus />
        {tried && goalError && <span class="error" role="alert">{goalError}</span>}
      </div>
      <div class="field">
        <label for="setup-git">{t('auth.first_run.model_for_commit_and_pull_request')}</label>
        <select id="setup-git" class="select" value={gitModel} onChange={(e) => setGitModel(e.currentTarget.value)}>
          {Object.entries(HARNESSES).map(([id, h]) => <optgroup label={h.name}>{h.models.map((m) => <option value={m}>{m}</option>)}</optgroup>)}
        </select>
      </div>
      <dl class="dl auth-summary">
        <dt>{t('auth.first_run.repository')}</dt>
        <dd>
          {found ? <>{t('auth.first_run.path_on_branch', { path: <span class="mono">{found.path}</span>, span: (children) => <span class="muted">{children}</span>, branch: found.branch })}</> : <button type="button" class="link" onClick={() => to(1)}>{t('auth.first_run.add_a_repository_first')}</button>}
        </dd>
        <dt>{t('auth.first_run.project_lead')}</dt>
        <dd>
          {sub || <>
          <span class="warn-text">{t('auth.first_run.no_subscription')}</span>
        </>}
        </dd>
        <dt>{t('auth.first_run.machine')}</dt>
        <dd>{t('auth.first_run.name_this_computer', { name: master.name, span: (children) => <span class="muted">{children}</span> })}</dd>
      </dl>
      {tried && !found && <p class="error-text auth-need" role="alert">{t('auth.first_run.a_project_needs_a_repository')}</p>}
    </>;
  }

  const waiting = step === 0 && Object.values(signin).includes('waiting');
  return <main class="auth setup">
    <header class="auth-top"><Brand /><button type="button" class="btn ghost" onClick={skipAll}>{t('auth.first_run.skip_setup')}</button></header>
    <form class="auth-card wide" onSubmit={next} novalidate>
      <Steps step={step} reach={reach} go={to} />
      <div class="auth-step" key={step}>{body}</div>
      <div class="auth-actions">
        {step > 0 && <button type="button" class="btn lg" onClick={() => to(step - 1)}><Icon name="arrow-left" size={14} /><span>{t('auth.first_run.back')}</span></button>}
        <span class="grow" />
        {step === 0 && !connected.length && <button type="button" class="btn lg ghost" disabled={waiting} onClick={() => to(1)}>{t('auth.first_run.skip_for_now')}</button>}
        <button type="submit" class="btn primary lg" disabled={(step === 0 && waiting) || (step === 1 && checking)}>
          <span>{step === 2 ? t('auth.first_run.create_project') : t('auth.first_run.continue')}</span>
          {step < 2 && <Icon name="arrow-right" size={14} />}
        </button>
      </div>
    </form>
    <p class="auth-under">{t('auth.first_run.step_of_3', { step: step + 1 })}</p>
  </main>;
}

// ---- the first run on a server (sprint E of the rest of the website) ------------------------------------------------
// The first run opens on a server with no repository whose first run is not done. The step Harnesses is part 6's. The
// step Repository inspects a folder of an online machine and adds it, and the step First project stores the model for
// Git messages and creates the project with the defaults of New project. Finishing or skipping marks the run done.

/** True when the server keeps the mark of the first run and the run is not done. Undefined until the settings arrive. */
export function serverFirstRunPending(): boolean | undefined {
  if (!settingsOffered()) return false;
  const record = serviceSettings();
  return record ? !record.settings.firstRunDone : undefined;
}

/** True when a server opens the first run: it has no repository, and its first run is not done. */
export const serverFirstRunOpens = (s: State): boolean => s.server.repositoryMode && s.repos.length === 0 && serverFirstRunPending() === true;

// The model for Git messages that the step offers first: a Haiku model that a signed-in harness describes, as the mock's
// default, then the first model of a signed-in harness.
function gitModels(scope: SessionScope | null): { harness: string; models: { id: string; label: string }[] }[] {
  const byHarness = new Map<string, Map<string, string>>();
  for (const choice of (scope && currentChoices(scope)) || []) {
    if (choice.result.case !== 'description' || !choice.result.value.signedIn) continue;
    const models = byHarness.get(choice.harness) ?? new Map<string, string>();
    for (const m of choice.result.value.models) models.set(m.id, m.label || m.id);
    byHarness.set(choice.harness, models);
  }
  return [...byHarness].map(([harness, models]) => ({ harness, models: [...models].map(([id, label]) => ({ id, label })) }));
}
const modelKey = (harness: string, id: string) => harness + '\n' + id;

function ServerFirstRun({ s }: ScreenProps) {
  const [scope] = useState(captureSession);
  const defaults = useHarnessSettings(scope);
  const [step, setStep] = useState(0);
  const [reach, setReach] = useState(0);
  const [tried, setTried] = useState(false);
  const signIns = useSignIns(scope).rows;
  const connected = SIGN_IN_STEP_HARNESSES.filter((h) => workingAnywhere(s, signIns, h));
  const to = (i: number) => { setTried(false); setStep(i); setReach((r) => Math.max(r, i)); };
  const isCurrent = () => !!scope?.isCurrent();

  // The step Repository.
  const online = s.machines.filter((m) => m.status === 'online');
  const [chosen, setChosen] = useState('');
  const clientId = online.some((m) => m.id === chosen) ? chosen : defaultFolderMachine(s.machines);
  const machine = s.machines.find((m) => m.id === clientId);
  const [path, setPath] = useState('');
  const [checking, setChecking] = useState(false);
  const [facts, setFacts] = useState<{ clientId: string; path: string; value: FolderFacts } | null>(null);
  const [folderError, setFolderError] = useState('');
  const [added, setAdded] = useState<{ clientId: string; path: string; repositoryId: string; branch: string } | null>(null);
  const [working, setWorking] = useState(false);
  const addition = useRef<FolderIntent | null>(null);
  const trimmed = path.trim().replace(/(.)\/+$/, '$1');
  const pathError = !trimmed ? t('auth.check_path.enter_the_folder_that_holds_the') : !/^(~|\/)/.test(trimmed) ? t('auth.check_path.use_a_full_path_such_as') : '';
  const found = facts && facts.clientId === clientId && facts.path === trimmed ? facts.value : null;
  useEffect(() => {
    setFacts(null); setFolderError('');
    if (step !== 1 || !scope || !clientId || pathError) { setChecking(false); return; }
    const controller = new AbortController();
    const intent = folderIntent({ procedure: 'inspect', clientId, path: trimmed });
    const current = () => !controller.signal.aborted && isCurrent();
    setChecking(true);
    const timer = setTimeout(async () => {
      try {
        const reply = await inspectFolder(intent, { client: scope.clients.projects, signal: AbortSignal.any([controller.signal, scope.signal]), isCurrent: current });
        if (!reply || !current()) return;
        if (reply.facts) setFacts({ clientId, path: trimmed, value: reply.facts });
        else setFolderError(folderRejected);
      } catch (error) {
        if (!current() || expireSession(scope, error)) return;
        setFolderError(folderFailure(error).text);
      }
      setChecking(false);
    }, 550);
    return () => { controller.abort(); clearTimeout(timer); };
  }, [step, clientId, trimmed]);
  const addFolder = async () => {
    if (!scope || !found) return;
    if (added?.clientId === clientId && added.path === trimmed) return to(2);
    const known = addition.current;
    const intent = known && known.clientId === clientId && known.path === trimmed ? known : folderIntent({ procedure: 'add', clientId, path: trimmed });
    addition.current = intent;
    setWorking(true); setFolderError('');
    try {
      const reply = await addRepository(intent, { client: scope.clients.projects, signal: scope.signal, isCurrent });
      if (!reply) return;
      if (!reply.repository?.id) { setFolderError(folderRejected); return; }
      addition.current = null;
      setAdded({ clientId, path: trimmed, repositoryId: reply.repository.id, branch: found.checkedOutBranch ?? found.mainBranch });
      to(2);
    } catch (error) {
      if (expireSession(scope, error)) return;
      const failure = folderFailure(error);
      if (!failure.retry) addition.current = null;
      setFolderError(failure.text);
    } finally {
      setWorking(false);
    }
  };

  // The step First project.
  const [goal, setGoal] = useState('');
  const [createdProject, setCreatedProject] = useState('');
  const models = gitModels(scope);
  const first = models.flatMap((g) => g.models.map((m) => ({ harness: g.harness, ...m })));
  const preferred = first.find((m) => /haiku/i.test(m.label)) ?? first[0];
  const [gitModel, setGitModel] = useState<string | null>(null);
  const model = gitModel ?? (preferred ? modelKey(preferred.harness, preferred.id) : '');
  const [feedback, setFeedback] = useState('');
  const creation = useRef<ProjectIntent | null>(null);
  const goalError = !goal.trim() ? t('auth.first_run.write_the_goal') : null;
  const leadOptions = scope && added ? realLeadChoiceOptions(scope, added.clientId) : [];
  const lead = leadOptions.find((c) => c.harness === 'claude') ?? leadOptions[0];
  const [pickedMode, setPickedMode] = useState<RunMode>();
  const runMode = leadRunMode(lead?.interactiveSupport, defaults?.harnesses.find((item) => item.harness === lead?.harness)?.runMode, pickedMode);
  const markDone = (edit: (next: ServiceSettings) => void = () => {}) => saveServiceSettings((next) => { edit(next); next.firstRunDone = true; });
  const openProject = async (projectId: string) => {
    const [harness = '', modelId = ''] = model.split('\n');
    const saved = await markDone((settings) => { if (harness && modelId) settings.gitMessages = create(GitMessagesModelSchema, { harness, modelId }); });
    if (saved.refused) act.toast(saved.refused, 'error');
    go(`/p/${projectId}/end-result`);
  };
  const finish = async () => {
    if (working) return;
    setTried(true);
    if (goalError || !added || !scope) return;
    if (createdProject) {
      setWorking(true);
      try { await openProject(createdProject); } finally { setWorking(false); }
      return;
    }
    const body = { clientId: added.clientId, repositoryId: added.repositoryId, goal: goal.trim(), harness: lead?.harness ?? 'claude', runMode };
    const known = creation.current;
    const intent = known && JSON.stringify(known.body) === JSON.stringify(body) ? known : projectIntent(body);
    creation.current = intent;
    setWorking(true); setFeedback('');
    try {
      const reply = await createProject(intent, { scope, signal: scope.signal, isCurrent });
      if (!reply) return;
      creation.current = null;
      if (agentFilesOffered()) setCreatedProject(reply.projectId);
      else await openProject(reply.projectId);
    } catch (error) {
      if (expireSession(scope, error)) return;
      if (!agentActionUnresolved(error)) creation.current = null;
      setFeedback(agentActionFailure(error));
    } finally {
      setWorking(false);
    }
  };
  const skipAll = async () => {
    const saved = await markDone();
    if (saved.refused) { act.toast(saved.refused, 'error'); return; }
    go('/home');
  };

  const next = (e?: SubmitEvent) => {
    e?.preventDefault();
    setTried(true);
    if (step === 0 && connected.length) to(1);
    else if (step === 1 && found) void addFolder();
    else if (step === 2) void finish();
  };

  let body;
  if (step === 0) body = <>
    <FirstRunSignIns s={s} waitingMachines={s.joining.length ? <WaitingMachines s={s} /> : undefined} />
    {tried && !connected.length && <p class="error-text auth-need" role="alert">{t('auth.first_run.no_harness_signed_in')}</p>}
  </>;
  else if (step === 1) {
    const branch = found ? found.checkedOutBranch ?? found.mainBranch : '';
    const saved = s.repos.flatMap((r) => (r.folderRecords ?? []).filter((x) => x.clientId === clientId).map((x) => x.resolvedPath));
    body = <>
      <h2>{t('auth.first_run.add_a_repository')}</h2>
      {online.length > 1 && <div class="field">
        <label for="setup-machine">{t('auth.first_run.machine')}</label>
        <select id="setup-machine" class="select" value={clientId} onChange={(e) => setChosen(e.currentTarget.value)}>
          {online.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
        </select>
      </div>}
      <div class="field">
        <label for="setup-path">{t('auth.first_run.repository_folder_on_name', { name: machine?.name ?? '' })}</label>
        <input id="setup-path" class={cx('input lg mono', tried && (pathError || folderError) && 'invalid')} value={path} spellcheck={false} autocapitalize="off" autocomplete="off" onInput={(e) => setPath(e.currentTarget.value)} autofocus />
        <div class="auth-check" aria-live="polite">
          {checking ? <><Spinner size={13} /><span class="muted">{t('auth.first_run.looking_in_the_folder')}</span></>
            : found ? <>
              <Icon name="circle-check" size={14} class="success-text" />
              <span>
                <b>{t('auth.first_run.git_repository_found')}</b>
                {found.remote ? <>{" "}{t('auth.first_run.branch_remote', { branch: <span class="mono">{branch}</span>, remote: <span class="mono">{found.remote}</span> })}</>
                  : <>{" "}{t('auth.first_run.branch_no_remote', { branch: <span class="mono">{branch}</span> })}</>}
              </span>
            </>
            : folderError || (tried && pathError) ? <>
              <Icon name="circle-alert" size={14} class={tried ? 'error-text' : 'faint'} />
              <span class={tried ? 'error-text' : 'muted'}>{folderError || pathError}</span>
            </> : null}
        </div>
      </div>
      {saved.length > 0 && <div class="auth-suggest">
        <ul>
          {saved.map((p) => <li key={p}>
            <button type="button" class={cx('auth-pick', trimmed === p && 'on')} onClick={() => setPath(p)}>
              <Icon name="folder-git-2" size={14} />
              <span class="mono truncate">{p}</span>
            </button>
          </li>)}
        </ul>
      </div>}
    </>;
  } else {
    body = <>
      <h2>{t(createdProject ? 'auth.first_run.first_project_created' : 'auth.first_run.start_the_first_project')}</h2>
      {added && <WaitingRepositoryFiles key={added.repositoryId} repositoryId={added.repositoryId} />}
      {!createdProject && <><div class="field">
        <label for="setup-goal">{t('auth.first_run.goal')}</label>
        <textarea id="setup-goal" class={cx('textarea', tried && goalError && 'invalid')} rows={4} value={goal} placeholder={t('auth.first_run.make_a_mock_for_the_lgtm')} onInput={(e) => setGoal(e.currentTarget.value)} autofocus />
        {tried && goalError && <span class="error" role="alert">{goalError}</span>}
      </div>
      <LeadRunModeField id="setup-run-mode" support={lead?.interactiveSupport} value={runMode} onChange={setPickedMode} />
      <div class="field">
        <label for="setup-git">{t('auth.first_run.model_for_commit_and_pull_request')}</label>
        <select id="setup-git" class="select" value={model} onChange={(e) => setGitModel(e.currentTarget.value)}>
          {!first.length && <option value="">{t('settings.git.not_chosen')}</option>}
          {models.map((g) => <optgroup key={g.harness} label={harnessName(g.harness)}>
            {g.models.map((m) => <option key={m.id} value={modelKey(g.harness, m.id)}>{m.label}</option>)}
          </optgroup>)}
        </select>
      </div>
      <dl class="dl auth-summary">
        <dt>{t('auth.first_run.repository')}</dt>
        <dd>
          {added ? t('auth.first_run.path_on_branch', { path: <span class="mono">{added.path}</span>, span: (children) => <span class="muted">{children}</span>, branch: added.branch })
            : <button type="button" class="link" onClick={() => to(1)}>{t('auth.first_run.add_a_repository_first')}</button>}
        </dd>
        <dt>{t('auth.first_run.project_lead')}</dt>
        <dd>{lead ? harnessName(lead.harness) : <span class="warn-text">{t('auth.first_run.no_subscription')}</span>}</dd>
        <dt>{t('auth.first_run.machine')}</dt>
        <dd>{machine?.name}</dd>
      </dl>
      {tried && !added && <p class="error-text auth-need" role="alert">{t('auth.first_run.a_project_needs_a_repository')}</p>}
      {feedback && <p class="error-text auth-need" role="alert">{feedback}</p>}
      </>}
    </>;
  }

  // The approval rows have their own forms. The remaining steps share the setup form.
  const Card = step === 0 ? 'div' : 'form';
  return <main class="auth setup">
    <header class="auth-top"><Brand />{!createdProject && <button type="button" class="btn ghost" disabled={working} onClick={() => void skipAll()}>{t('auth.first_run.skip_setup')}</button>}</header>
    <Card class="auth-card wide" {...(step > 0 ? { onSubmit: next, noValidate: true } : {})}>
      <Steps step={step} reach={reach} go={to} locked={!!createdProject || working} />
      <div class="auth-step" key={step}>{body}</div>
      <div class="auth-actions">
        {step > 0 && !createdProject && <button type="button" class="btn lg" disabled={working} onClick={() => to(step - 1)}><Icon name="arrow-left" size={14} /><span>{t('auth.first_run.back')}</span></button>}
        <span class="grow" />
        {step === 0 && !connected.length && <button type="button" class="btn lg ghost" onClick={() => to(1)}>{t('auth.first_run.skip_for_now')}</button>}
        <button type={step === 0 ? 'button' : 'submit'} onClick={step === 0 ? () => next() : undefined}
          class="btn primary lg" disabled={working || (step === 1 && (checking || !found))} aria-busy={working}>
          <span>{createdProject ? t('app.project_view.open_project') : step === 2 ? t('auth.first_run.create_project') : t('auth.first_run.continue')}</span>
          {step < 2 && <Icon name="arrow-right" size={14} />}
        </button>
      </div>
    </Card>
    <p class="auth-under">{t('auth.first_run.step_of_3', { step: step + 1 })}</p>
  </main>;
}

export function seedAuth() {}

// The saved engine steps use this same three-step layout. Discovery is a read, and
// registering a folder is the only operation that establishes whether it is a repository.
function LiveFirstRun({ s }: ScreenProps) {
  // The engine's setup record, as the live website maps it.
  const data = s.setupData as Loose | null | undefined;
  const [view, setView] = useState<number | null>(null), [path, setPath] = useState(''), [found, setFound] = useState<Loose | null>(null);
  const [goal, setGoal] = useState(''), [workspace, setWorkspace] = useState(''), [shell, setShell] = useState('');
  useEffect(() => { void board.loadSetup(); }, []);
  useEffect(() => { if (data) { setWorkspace(data.workspace); setShell(data.shell); } }, [data?.workspace, data?.shell]);
  const step = view == null ? data?.step || 0 : view;
  useEffect(() => { if (data?.completed) go('/home'); }, [data?.completed]);
  const reach = data?.step || 0;
  const working = ['read-setup', 'setup', 'setup-settings', 'setup-repository', 'create-project'].some(board.busy);
  const change = async (next: number) => {
    if (working) return;
    if (next <= reach) { setView(next); return; }
    const reply = await board.advanceSetup(next);
    if (reply) setView(next);
  };
  const next = async (event: SubmitEvent) => {
    event.preventDefault(); if (working) return;
    if (step === 0) {
      if (!workspace.trim() || !shell.trim()) return;
      const reply = await board.saveSetupSettings({ workspaceFolder: workspace.trim(), shell: shell.trim() });
      if (reply) await change(1);
    } else if (step === 1) {
      const reply = found || await board.registerSetupRepository(path);
      if (reply) { setFound(reply); await change(2); }
    } else if (goal.trim() && found) {
      const created = s.ui.setupCreated as string | undefined;
      if (created) {
        const completed = await board.run('setup', () => import('../engine').then((engine) => engine.request('project.setup.complete', { projectId: created })));
        if (completed) go(`/p/${created}/board`);
      } else await board.createProject({ repo: found.repo, goal: goal.trim() }, { setup: true });
    }
  };
  return <main class="auth setup">
    <header class="auth-top"><Brand /><button type="button" class="btn ghost" onClick={refuse}>{t('auth.live_first_run.skip_setup')}</button></header>
    <form class="auth-card wide" onSubmit={next} novalidate aria-busy={working}>
      <Steps step={step} reach={reach} go={change} />
      <div class="auth-step" key={step}>
        {!data ? <>
          <p class="muted" role="status">{t('auth.live_first_run.loading_setup')}</p>
          <button type="button" class="btn" disabled={working} onClick={() => board.loadSetup()}>{t('auth.live_first_run.retry')}</button>
        </>
          : step === 0 ? <>
            <h2>{t('auth.live_first_run.connect_a_subscription')}</h2>
            <div class="auth-options" role="radiogroup" aria-label={t('auth.live_first_run.harness')}>
              {data.harnesses.map((h: Loose) => <div class="auth-option" key={h.harness}>
              <div class="auth-option-head">
                <span class="grow">
                  <b>{h.harness}</b>
                  <small>{h.installed ? t('auth.live_first_run.installed') : t('auth.live_first_run.not_installed')} · {h.configured ? t('auth.live_first_run.configured') : t('auth.live_first_run.not_configured')}</small>
                </span>
              </div>
              <div class="auth-option-body">
                {h.accounts.map((a: Loose) => <p key={a.accountId}>{a.accountId} · {a.state}</p>)}
                <button type="button" class="btn" onClick={refuse}>{t('auth.live_first_run.sign_in_with_harness', { harness: h.harness })}</button>
              </div>
            </div>)}
            </div>
            {!data.available && <p class="error-text" role="alert">{data.reason}</p>}
            <div class="field">
              <label for="setup-workspace">{t('auth.live_first_run.workspace_folder')}</label>
              <input id="setup-workspace" class="input mono" value={workspace} disabled={working} onInput={(e) => setWorkspace(e.currentTarget.value)} />
            </div>
            <div class="field">
              <label for="setup-shell">{t('auth.live_first_run.shell')}</label>
              <input id="setup-shell" class="input" value={shell} disabled={working} onInput={(e) => setShell(e.currentTarget.value)} />
            </div>
            <button type="button" class="btn" disabled={working} onClick={() => board.loadSetup()}>{t('auth.live_first_run.refresh_discovery')}</button>
          </>
          : step === 1 ? <>
            <h2>{t('auth.live_first_run.add_a_repository')}</h2>
            <div class="field">
              <label for="setup-path">{t('auth.live_first_run.repository_folder_on_local')}</label>
              <input id="setup-path" class="input lg mono" value={path} disabled={working} onInput={(e) => { setPath(e.currentTarget.value); setFound(null); }} />
            </div>
            <div class="auth-check" aria-live="polite">
              {found ? <span class="success-text">{(t('auth.live_first_run.repository_registered') + " ")}{found.path}</span> : ''}
            </div>
            <div class="auth-suggest">
              <span class="label">{t('auth.live_first_run.found_in_workspace', { workspace: <span class="mono">{data.workspace}</span> })}</span>
              <ul>
                {data.repositories.map((r: Loose) => <li key={r.path}>
                <button type="button" class="auth-pick" onClick={() => { setPath(r.path); setFound(null); }}>
                  <Icon name="folder-git-2" size={14} />
                  <span class="mono">{r.path}</span>
                </button>
              </li>)}
              </ul>
            </div>
          </>
          : <>
            <h2>{t('auth.live_first_run.start_the_first_project')}</h2>
            <div class="field">
              <label for="setup-goal">{t('auth.live_first_run.goal')}</label>
              <textarea id="setup-goal" class="textarea" rows={4} value={goal} disabled={working} onInput={(e) => setGoal(e.currentTarget.value)} />
            </div>
            <div class="field">
              <label for="setup-git">{t('auth.live_first_run.model_for_commit_and_pull_request')}</label>
              <select id="setup-git" class="select" onChange={refuse}><option value="" /></select>
            </div>
            <dl class="dl auth-summary">
              <dt>{t('auth.live_first_run.repository')}</dt>
              <dd>{found?.path || <button type="button" class="link" onClick={() => change(1)}>{t('auth.live_first_run.add_a_repository_first')}</button>}</dd>
              <dt>{t('auth.live_first_run.project_lead')}</dt>
              <dd>
                {data.lead ? t(data.lead.model ? (data.lead.effort ? 'auth.first_run.all_choices' : 'auth.first_run.choices_model')
            : data.lead.effort ? 'auth.first_run.choices_effort' : 'auth.first_run.choices', {
            harness: data.lead.harness, account: data.lead.account._tag === 'named' ? data.lead.account.accountId : t('auth.first_run.any_ready_account'),
            model: data.lead.model, effort: data.lead.effort,
          }) : ''}
              </dd>
              <dt>{t('auth.live_first_run.machine')}</dt>
              <dd>{t('auth.live_first_run.local')}</dd>
            </dl>
            {s.ui.setupCreated && <p class="muted">{t('auth.live_first_run.the_project_exists_retry_to_finish')}</p>}
          </>}
      </div>
      <div class="auth-actions">
        {step > 0 && <button type="button" class="btn lg" disabled={working} onClick={() => change(step - 1)}>{t('auth.live_first_run.back')}</button>}
        <span class="grow" />
        <button type="submit" class="btn primary lg" disabled={working || !data || (step === 0 && (!workspace.trim() || !shell.trim())) || (step === 1 && !path.trim()) || (step === 2 && (!goal.trim() || !found))}>
          {working ? t('auth.live_first_run.working') : step === 2 ? s.ui.setupCreated ? t('auth.live_first_run.finish_setup') : t('auth.live_first_run.create_project') : t('auth.live_first_run.continue')}
        </button>
      </div>
    </form>
    <p class="auth-under">{t('auth.live_first_run.step_of_3', { step: step + 1 })}</p>
  </main>;
}
