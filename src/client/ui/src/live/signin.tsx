// Private terminal state lives only in this component. It never enters the store.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import type { Terminal as XTerminal } from '@xterm/xterm';
import { measureXterm, newXterm } from './terminal';
import { fitSize } from '../server/terminals';
import { copyText } from '../secure-context';
import { Icon, live, store, engineWrite, update, uid } from '../lib';
import { terminalFontStack } from '../font-preferences';
import * as engine from '../engine';
import * as liveGit from './git';
import type { Id, Subscription } from '../types';
import { t as tx } from '../texts';

/** The result of a local sign-in check. */
export interface SignInCheck { state: 'local-credential' | 'signed-out' | 'missing-executable' | 'unavailable' | string; signInCommand?: string; [more: string]: unknown }
export const checkWords = (check: SignInCheck | null | undefined): string => (({ 'local-credential': tx('live.signin.check_words.local_credential'), 'signed-out': tx('live.signin.check_words.signed_out'), 'missing-executable': tx('live.signin.check_words.missing_executable'), unavailable: tx('live.signin.check_words.unavailable') } as Record<string, string>)[check?.state as string] || tx('live.signin.check_words.unavailable'));
export const folderLabel = (account: Partial<Subscription> | null | undefined): string => account?.home || '~/' + (({ claude: '.claude', codex: '.codex', antigravity: '.gemini/antigravity-cli', cursor: '.cursor' } as Record<string, string>)[account?.harness as string] || 'the harness default folder');
export async function addAccount(harness: string, name: string, folder: string, home: string, machine: Id): Promise<Subscription> {
  if (!live.on) {
    const account: Subscription = { id: uid('sub'), harness, name, machine, enabled: true, signInKnown: true, signedIn: false, home: folder === 'advanced' ? home : folder === 'separate' ? '/home/maya/.lgtm/accounts/' + harness + '/sample-account' : '', usage: null, window: null, model: '' };
    update(s => s.subscriptions.push(account)); return account;
  }
  const { account } = await engine.request('client.harness.account.add', { harnessId: harness, name, folder, ...(folder === 'advanced' ? { home } : {}) });
  // Only the engine's account reply adds a row. No optimistic record is created.
  engineWrite({ subscriptions: [...store.state.subscriptions, { id: account.id, harness: account.harness, name: account.displayName || account.id, home: account.home || '', machine: 'local', enabled: account.enabled !== false, signInKnown: false, signedIn: false, model: '', usage: null, window: null }] });
  await liveGit.refreshAccounts();
  return account;
}
function applyCheck(account: Subscription, check: SignInCheck): void {
  if (live.on) { void liveGit.run('read-service', liveGit.refreshAccounts); return; }
  if (!['local-credential', 'signed-out'].includes(check.state)) return;
  const patch = { subscriptions: store.state.subscriptions.map(a => a.id === account.id ? { ...a, signInKnown: true, signedIn: check.state === 'local-credential' } : a) };
  update(s => { s.subscriptions = patch.subscriptions; });
}
export function useSignIn() {
  const [session, setSession] = useState<string | null>(null), [output, setOutput] = useState<string[]>([]), [check, setCheck] = useState<SignInCheck | null>(null), [error, setError] = useState(''), [pending, setPending] = useState(false);
  const current = useRef<string | null>(null), detach = useRef<(() => void) | null>(null), accountRef = useRef<Subscription | null>(null), outputSize = useRef(0), timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined), alive = useRef(true);
  const stop = () => {
    if (!current.current) return;
    if (live.on) void engine.request('client.harness.signin.stop', { sessionId: current.current }).catch(() => { if (alive.current) setError(tx('live.signin.use_sign_in.the_terminal_disconnected_the_service_stops')); });
    else { finish({ state: 'signed-out' }); if (alive.current) setError(tx('signins.attempt.cancelled')); }
  };
  const finish = (result: SignInCheck) => { clearTimeout(timer.current); current.current = null; if (!alive.current) return; setCheck(result); applyCheck(accountRef.current!, result); };
  useEffect(() => () => { alive.current = false; stop(); detach.current?.(); clearTimeout(timer.current); }, []);
  const start = async (account: Subscription) => {
    if (pending || current.current && !error) return;
    setPending(true); setError(''); setCheck(null); setSession(null); setOutput([]); outputSize.current = 0; detach.current?.(); accountRef.current = account;
    try {
      if (live.on && current.current) {
        await engine.request('client.harness.signin.stop', { sessionId: current.current });
        current.current = null;
      }
      if (!live.on) {
        current.current = 'sample';
        setSession('sample');
        setOutput([account.harness === 'antigravity'
          ? tx('live.signin.use_sign_in.sample_google_authorization_code')
          : tx('live.signin.use_sign_in.sample_code'), '\r\n']);
        if (!usesAuthorizationCode(account.harness)) timer.current = setTimeout(() => finish({ state: 'local-credential' }), 8000);
        return;
      }
      const reply = await engine.request('client.harness.signin.start', { accountId: account.id });
      current.current = reply.sessionId;
      if (!alive.current) { stop(); return; }
      setSession(reply.sessionId);
      detach.current = engine.connection().signInOutput!(reply.sessionId, item => {
        if (item._tag === 'output') {
          const text = item.text.slice(0, 65536 - outputSize.current);
          outputSize.current += text.length;
          if (text) setOutput((pieces) => [...pieces, text]);
        } else finish(item.check);
      }, () => { current.current = null; if (alive.current) { setError(tx('live.signin.use_sign_in.the_sign_in_terminal_disconnected_retry')); setCheck({ state: 'unavailable' }); } });
    } catch (e) { if (alive.current) setError((e as Error).message || tx('live.signin.use_sign_in.the_sign_in_program_could_not')); }
    finally { if (alive.current) setPending(false); }
  };
  const write = (value: TerminalData) => {
    const text = typeof value === 'string' ? value : new TextDecoder().decode(value);
    if (!current.current || !text) return;
    if (!live.on) { finish({ state: 'local-credential' }); return; }
    void engine.request('client.harness.signin.write', { sessionId: current.current, text }).catch(() => { if (alive.current) setError(tx('live.signin.use_sign_in.the_sign_in_no_longer_accepts')); });
  };
  return { start, stop, write, session, output, check, error, pending, running: !!session && !check && !error };
}
export type SignIn = ReturnType<typeof useSignIn>;
type TerminalData = string | Uint8Array;

interface SignInTerminal {
  output: TerminalData[];
  running: boolean;
  stop: () => void;
  write: (data: TerminalData, authorizationCode?: boolean) => void;
  resize?: (cols: number, rows: number) => void;
}

export const usesAuthorizationCode = (harness: string) => harness === 'claude' || harness === 'antigravity';

export function webAddress(value: string): string {
  try {
    const address = new URL(value);
    if (['http:', 'https:'].includes(address.protocol) && !address.username && !address.password) return value;
  } catch { /* The program has still to finish drawing the address. */ }
  return '';
}

/** The sample and the legacy connection expose their address in their output. */
function localSignInAddress(terminal: SignIn): string {
  if (!live.on) return 'https://example.test/signin';
  return outputAddress(terminal.output.join(''));
}

export function outputAddress(output: string): string {
  const target = /\x1b\]8;[^;]*;(https?:[^\x07\x1b]+)(?:\x07|\x1b\\)/.exec(output)?.[1];
  return webAddress(target ?? /(https?:\/\/[^\s<>"'\x00-\x1f]+)(?=[\s\x1b])/.exec(output)?.[1] ?? '');
}

function TerminalPanel({ terminal, visible, address }: { terminal: SignInTerminal; visible: boolean; address?: string }) {
  const host = useRef<HTMLDivElement>(null);
  const latest = useRef({ terminal, visible });
  latest.current = { terminal, visible };
  const view = useRef<{ xterm: XTerminal; seen: number } | null>(null);
  const [ready, setReady] = useState(false);
  const pasting = useRef(false);
  const [pasted, setPasted] = useState(false);
  const pasteStatus = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    if (visible && pasted) pasteStatus.current?.scrollIntoView({ block: 'nearest' });
  }, [visible, pasted]);
  const [renderError, setRenderError] = useState(false);
  const { termFont: font, terminalFontName } = store.state.prefs;
  const fontFamily = terminalFontStack(terminalFontName);
  useEffect(() => {
    let gone = false;
    void newXterm({ cols: 80, rows: 24, fontFamily, fontSize: font, scrollback: 1000, disableStdin: true }).then((xterm) => {
      if (gone) { xterm.dispose(); return; }
      xterm.open(host.current!);
      xterm.textarea?.setAttribute('aria-label', tx('live.signin.terminal_panel.sign_in_terminal'));
      xterm.attachCustomKeyEventHandler((e) => !(e.key === 'Tab' && e.shiftKey));
      const output = latest.current.terminal.output;
      for (const data of output) xterm.write(data);
      view.current = { xterm, seen: output.length };
      xterm.write('', () => {
        if (gone) return;
        const acceptsInput = () => latest.current.visible && latest.current.terminal.running;
        xterm.onData((data) => {
          if (!acceptsInput()) return;
          latest.current.terminal.write(data);
          if (pasting.current) {
            pasting.current = false;
            setPasted(true);
          } else if (data.includes('\r') || data.includes('\n')) setPasted(false);
        });
        xterm.onBinary((data) => {
          if (acceptsInput()) latest.current.terminal.write(Uint8Array.from(data, (c) => c.charCodeAt(0)));
        });
        setReady(true);
      });
    }).catch(() => { if (!gone) setRenderError(true); });
    return () => { gone = true; view.current?.xterm.dispose(); view.current = null; };
  }, []);
  useLayoutEffect(() => {
    const current = view.current;
    if (!current) return;
    for (const data of terminal.output.slice(current.seen)) current.xterm.write(data);
    current.seen = terminal.output.length;
    current.xterm.options.disableStdin = !ready || !visible || !terminal.running;
  }, [terminal.output, terminal.running, visible, ready]);
  useLayoutEffect(() => {
    const el = host.current, xterm = view.current?.xterm;
    if (!el || !xterm || !visible || !ready) return;
    xterm.options.fontFamily = fontFamily;
    xterm.options.fontSize = font;
    if (!terminal.resize) return;
    const fit = () => {
      const size = measureXterm(el, xterm, font);
      if (!size) return;
      const { cols, rows } = fitSize(size.cols, size.rows);
      if (cols === xterm.cols && rows === xterm.rows) return;
      xterm.resize(cols, rows);
      latest.current.terminal.resize?.(cols, rows);
    };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(el);
    return () => observer.disconnect();
  }, [visible, ready, fontFamily, font, !!terminal.resize]);
  useLayoutEffect(() => {
    if (visible && ready && !matchMedia('(max-width: 860px)').matches) view.current?.xterm.focus();
  }, [visible, ready]);
  return <section hidden={!visible} class="signin-terminal" aria-label={tx('live.signin.terminal_panel.sign_in_terminal')}>
    <div class="signin-terminal-head">
      {pasted && terminal.running
        ? <span ref={pasteStatus} role="status" class="success-text">
            <b class="mono" aria-hidden="true">********</b> <span>{tx('signins.terminal_pasted')}</span>
          </span>
        : <b>{tx('live.signin.terminal_panel.sign_in_terminal')}</b>}
      <button type="button" class="btn sm" disabled={!terminal.running} onClick={terminal.stop}>{tx('live.signin.terminal_panel.stop')}</button>
    </div>
    <div ref={host} class="term-host signin-xterm" onPasteCapture={() => {
      // Native paste can run microtasks between capture and xterm's paste listener.
      // Let onData consume the flag and expire it next task if no input was sent.
      pasting.current = true;
      setTimeout(() => { pasting.current = false; }, 0);
    }} onKeyDown={(e) => { if (e.key === 'Escape' || e.key === 'Enter') e.stopPropagation(); }} />
    {renderError && <p role="alert" class="error-text">{tx('signins.terminal_unavailable')}</p>}
    {address && <a class="link signin-terminal-link" href={address} target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">{address}</a>}
  </section>;
}

export function SignInPanel({ terminal, guided, registry, address, harness, account, success, error, retry }: {
  terminal: SignInTerminal | undefined; guided: boolean; registry?: boolean; address: string; harness: string; account: string;
  success: boolean; error: string; retry: () => void;
}) {
  const [open, setOpen] = useState(!guided);
  const [opened, setOpened] = useState(!guided);
  const [code, setCode] = useState('');
  const [sent, setSent] = useState(false);
  const submitted = useRef(false);
  const draft = code.trim();
  const canSend = !!address && !!terminal?.running && !!draft && !/[^!-~]/.test(draft) && draft.length < 4096 && !sent;
  const send = () => {
    if (!terminal || !canSend || submitted.current) return;
    submitted.current = true;
    setSent(true);
    setCode('');
    terminal.write(draft + '\r', true);
  };
  if (success) return <p class="success-text" role="status">{tx('signins.signed_in_account', { account })}</p>;
  if (error) return <div class="term-bar error signin-error" role="alert">
    <span>{error}</span>
    <button type="button" class="btn sm" onClick={retry}>{tx('signins.try_again')}</button>
  </div>;
  if (!terminal) return null;
  return <div class="signin-flow">
    {registry && address && <a class="btn primary" href={address} target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">
      {tx('signins.open_sign_in_page', { harness })}
    </a>}
    {guided && <ol class="signin-steps">
        <li>
          {address ? <div class="signin-step-actions">
            <a class="btn primary" href={address} target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">
              {tx('signins.open_sign_in_page', { harness })}
            </a>
            <button type="button" class="btn" onClick={() => void copyText(address).catch(() => {})}>{tx('live.signin.terminal_panel.copy')}</button>
          </div> : <span role="status" class="muted">{tx('live.signin.terminal_panel.starting_sign_in')}</span>}
        </li>
        <li>
          <label class="field">
            {tx('signins.code_from_that_page')}
            <input class="input mono" type="password" value={code} autocomplete="off" spellcheck={false}
              disabled={!address || !terminal.running || sent} onInput={(e) => setCode(e.currentTarget.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') e.preventDefault(); }}
              onPaste={(e) => {
                const pasted = e.clipboardData?.getData('text');
                if (pasted === undefined) return;
                e.preventDefault();
                setCode(pasted.trim());
              }} />
          </label>
          <button type="button" class="btn primary" disabled={!canSend} onClick={send}>{tx('signins.finish_sign_in')}</button>
        </li>
      </ol>}
    {sent && terminal.running && <p class="row muted" style="gap:8px" role="status" aria-label={tx('signins.signing_in')}>
      <Icon name="loader-circle" size={14} class="auth-spin" />
      {tx('signins.signing_in')}
    </p>}
    <button type="button" class="btn sm" aria-expanded={open} onClick={() => { setOpened(true); setOpen(!open); }}>
      {open ? tx('signins.hide_terminal') : tx('signins.show_terminal')}
    </button>
    {opened && <TerminalPanel terminal={terminal} visible={open} address={guided || registry ? undefined : address} />}
  </div>;
}


export function LocalSignInPanel({ terminal, account, harness, retry }: {
  terminal: SignIn; account: string; harness: string; retry: () => void;
}) {
  if (!terminal.session && terminal.pending) return <p class="muted" role="status">{tx('live.signin.terminal_panel.starting_sign_in')}</p>;
  return <SignInPanel key={terminal.session} terminal={terminal.session ? terminal : undefined}
    address={localSignInAddress(terminal)} guided={usesAuthorizationCode(harness)} harness={harness === 'antigravity'
      ? tx('signins.google') : tx('signins.claude_code')} account={account}
    success={terminal.check?.state === 'local-credential'}
    error={terminal.error || (terminal.check && terminal.check.state !== 'local-credential' ? tx('signins.program_ended') : '')}
    retry={retry} />;
}
