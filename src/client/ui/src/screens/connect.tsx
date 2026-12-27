// The first screen of a website that has no server yet: it asks for the server's address.
// In the desktop, another server opens in the desktop's one window, after the desktop checked it.
import { useEffect, useRef, useState } from 'preact/hooks';
import { desktop, desktopSite } from '../desktop';
import { Icon, cx } from '../lib';
import { passWelcome } from '../welcome';
import { fixedAddress, isLoopbackHost, serverUrl } from '../server/address';
import { connect } from '../server/sync';
import type { State } from '../types';
import { t } from '../texts';

export function Connect({ s }: { s: State }) {
  const [opening, setOpening] = useState(false);
  const [failure, setFailure] = useState('');
  const server = s.server;
  const busy = opening || server.status === 'connecting';
  const [text, setText] = useState((desktopSite() && server.address === '/') ? '' : server.address);
  // The desktop names the server that it could not open after this screen shows.
  useEffect(() => { if (desktopSite() === 'choice' && server.address) setText(server.address); }, [server.address]);
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => { if (!busy) field.current?.focus(); }, [busy, server.error]);
  const fixed = fixedAddress();
  const submit = async (e: SubmitEvent) => {
    e.preventDefault();
    if (busy) return;
    // A paste and submit can arrive before the next render.
    const address = field.current?.value ?? text;
    if (fixed || !desktopSite()) { void connect(fixed ?? address); return; }
    setFailure(''); setOpening(true);
    try {
      const url = serverUrl(address);
      if (new URL(url).origin === location.origin) {
        setFailure(t('connect.connect.enter_another_studio_server_address_or'));
        return;
      }
      // The window already shows this server when the desktop leaves it open.
      const { error, open } = await desktop('server', url);
      if (error) setFailure(error);
      else if (open) void connect('/');
    } catch { setFailure(t('connect.connect.enter_the_full_server_address_including')); }
    finally { setOpening(false); }
  };
  const personal = async () => {
    if (!desktopSite() || desktopSite() === 'personal') { passWelcome('personal'); void connect('/'); return; }
    setFailure(''); setOpening(true);
    const { error } = await desktop('personal');
    setOpening(false);
    if (error) setFailure(error);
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
              autocapitalize="off" spellcheck={false} aria-invalid={!!(server.error || failure)} aria-describedby="server-note" disabled={busy} onInput={(e) => { setText(e.currentTarget.value); setFailure(''); }} />
            <span id="server-note" class="error" role={failure || server.error ? 'alert' : null!}>{failure || server.error}</span>
          </div>}
        <button type="submit" class="btn primary lg block" disabled={busy}>
          {busy ? <><Icon name="loader-circle" size={14} class="auth-spin" /><span>{t('connect.connect.connecting')}</span></> : <span>{fixed ? t('connect.connect.try_again') : t('connect.connect.connect')}</span>}
        </button>
        {!fixed && (desktopSite() || window.studioBrowser) && isLoopbackHost(location.hostname) && <button class="btn lg block" type="button" disabled={busy}
          onClick={() => void personal()}>{t('connect.connect.personal_on_this_computer')}</button>}
      </form>
    </div>
  </main>;
}
