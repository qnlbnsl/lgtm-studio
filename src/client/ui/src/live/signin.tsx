// Private terminal state lives only in this component. It never enters the store.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import type { Terminal as XTerminal } from '@xterm/xterm';
import { measureXterm, newXterm } from './terminal';
import { fitSize } from '../server/terminals';
import { copyText } from '../secure-context';
import { Icon, store } from '../lib';
import { terminalFontStack } from '../font-preferences';
import { t as tx } from '../texts';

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


