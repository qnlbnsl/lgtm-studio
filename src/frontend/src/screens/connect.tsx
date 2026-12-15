// The first screen of a website that has no server yet: it asks for the server's address.
// A build that fixes the address with VITE_LGTM_SERVER never shows the field.
import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon, cx } from '../lib';
import { passWelcome } from '../welcome';
import { SAMPLE, fixedAddress, isLoopbackHost, serverUrl } from '../server/address';
import { connect } from '../server/sync';
import type { State } from '../types';
import { t } from '../texts';

declare global { interface Window { studioConnect?: { open(address: string): Promise<boolean> } } }

export function Connect({ s }: { s: State }) {
  const [opening, setOpening] = useState(false);
  const [failure, setFailure] = useState('');
  const server = s.server;
  const busy = opening || server.status === 'connecting';
  const [text, setText] = useState(server.address === SAMPLE ? '' : server.address);
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => { if (!busy) field.current?.focus(); }, [busy, server.error]);
  const fixed = fixedAddress();
  const submit = async (e: SubmitEvent) => {
    e.preventDefault();
    if (busy) return;
    if (fixed || !window.studioConnect || text.trim() === '/') { void connect(fixed ?? text); return; }
    setFailure(''); setOpening(true);
    try {
      const url = serverUrl(text);
      if (url === location.origin) { void connect('/'); return; }
      if (!await window.studioConnect.open(url)) setFailure('Studio could not reach this server. Check the address, including http:// or https:// and the port.');
    } catch { setFailure('Enter the full server address, including the protocol and port.'); }
    finally { setOpening(false); }
  };
  return <main class="auth">
    <div class="auth-card">
      <div class="auth-brand"><span class="auth-mark">{t('connect.connect.lg')}</span><div><h1>{t('connect.connect.lgtm_studio')}</h1><p>{t('connect.connect.connect_to_a_server')}</p></div></div>
      <form class="auth-form" onSubmit={submit} novalidate>
        {fixed
          ? server.error && <div class="callout error" role="alert"><Icon name="wifi-off" size={14} /><span>{server.error}</span></div>
          : <div class="field">
            <label for="server-address">{t('connect.connect.server_address')}</label>
            <input ref={field} id="server-address" class={cx('input lg mono', server.error && 'invalid')} value={text} placeholder={t('connect.connect.localhost_8787')} inputMode="url" autocomplete="url"
              autocapitalize="off" spellcheck={false} aria-invalid={!!(server.error || failure)} aria-describedby="server-note" disabled={busy} onInput={(e) => setText(e.currentTarget.value)} />
            <span id="server-note" class="error" role={failure || server.error ? 'alert' : null!}>{failure || server.error}</span>
          </div>}
        {!fixed && window.studioConnect && <p class="muted">For a local network, include http:// and the port. Close the connected window to return to Personal.</p>}
        <button type="submit" class="btn primary lg block" disabled={busy}>
          {busy ? <><Icon name="loader-circle" size={14} class="auth-spin" /><span>{t('connect.connect.connecting')}</span></> : <span>{fixed ? t('connect.connect.try_again') : t('connect.connect.connect')}</span>}
        </button>
        {!fixed && window.studioBrowser && isLoopbackHost(location.hostname) && <button class="btn lg block" type="button" disabled={busy}
          onClick={() => { passWelcome('personal'); void connect('/'); }}>Personal on this computer</button>}
        {!fixed && <button type="button" class="btn lg block" disabled={busy} onClick={() => void connect(SAMPLE)}>{t('connect.connect.use_sample_data')}</button>}
      </form>
    </div>
  </main>;
}
