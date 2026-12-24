import { useEffect, useRef, useState } from 'preact/hooks';
import { t } from '../texts';
import '../css/desktop-debug.css';

type DebugState = {
  enabled: boolean; showing: boolean; remote: boolean; address: string; busy: boolean;
  status: string; error: string; drops: number; missed: number; failure?: 'address' | 'failed';
};
type Action = 'status' | 'enable' | 'disable' | 'show' | 'hide' | 'connect' | 'disconnect';
declare global {
  interface Window {
    studioDebug?: { command(action: Action, value?: string): Promise<DebugState | undefined> };
  }
}

export function DesktopDebug() {
  const [state, setState] = useState<DebugState>();
  const [address, setAddress] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState('');
  const generation = useRef(0);
  const pending = useRef(false);
  async function send(action: Action) {
    if (pending.current) return;
    const change = action !== 'status';
    const ticket = ++generation.current;
    if (change) {
      pending.current = true;
      setBusy(true);
      setFailure('');
    }
    try {
      const reply = await window.studioDebug?.command(action, action === 'connect' ? address?.trim() ?? state?.address : undefined);
      if (ticket !== generation.current) return;
      if (!reply) throw Error();
      setState(reply);
      if (reply.failure) setFailure(t(reply.failure === 'address' ? 'debug.invalid' : 'debug.failed'));
      if (reply.remote) setAddress(undefined);
    } catch {
      if (ticket === generation.current) setFailure(t('debug.unavailable'));
    } finally {
      if (change) {
        pending.current = false;
        setBusy(false);
      }
    }
  }
  useEffect(() => {
    void send('status');
    const timer = window.setInterval(() => void send('status'), 900);
    return () => { generation.current++; clearInterval(timer); };
  }, []);
  const dest = address ?? state?.address ?? '';
  return <fieldset class="desktop-debug" disabled={busy || state?.busy || !state}>
    <section>
      <div class="debug-line">
        <label><input type="checkbox" checked={!!state?.enabled} onChange={() => void send(state?.enabled ? 'disable' : 'enable')} />{t('debug.enable')}</label>
        {state && <span role="status" class={state.error ? 'error' : 'muted'}>{state.status}</span>}
      </div>
      <p class="muted">{t('debug.description')}</p>
      <label><input type="checkbox" checked={!!state?.showing} disabled={!state?.enabled}
        onChange={() => void send(state?.showing ? 'hide' : 'show')} />{t('debug.show')}</label>
      <p class="muted">{t('debug.viewer')}</p>
      {!!state?.drops && <span>{t('debug.drops', { count: state.drops })}</span>}
      {!!state?.missed && <span>{t('debug.omitted', { count: state.missed })}</span>}
    </section>
    <section>
      <h2>{t('debug.remote')}</h2>
      <p class="muted">{t('debug.explain')}</p>
      <form onSubmit={e => { e.preventDefault(); if (state?.enabled && !state.remote) void send('connect'); }}>
        <label for="debug-address">{t('debug.address')}</label>
        <div class="debug-line">
          <input id="debug-address" class="input mono" type="text" autoComplete="off" spellcheck={false}
            disabled={!state?.enabled || state.remote} maxLength={80} placeholder="127.0.0.1:9443" value={dest}
            onInput={e => { setAddress(e.currentTarget.value); setFailure(''); }} />
          {state?.remote ? <button type="button" class="btn" onClick={() => void send('disconnect')}>{t('debug.disconnect')}</button>
            : <button type="submit" class="btn" disabled={!state?.enabled || !dest.trim()}>{t('debug.connect')}</button>}
        </div>
      </form>
      <p class="muted">{t('debug.privacy')}</p>
    </section>
    {(failure || state?.error) && <p role="alert" class="error">{failure || state?.error}</p>}
  </fieldset>;
}
