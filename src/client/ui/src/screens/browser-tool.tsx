import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { toast } from '../actions';
import { href, Icon } from '../lib';
import { browserCommand, shareBrowser, listenForTabs, type BrowserTab } from '../server/browser';
import type { SessionScope } from '../server/sync';
import { t } from '../texts';
import { Dialog } from '../ui';
import '../css/browser-tool.css';

// The list stays on this device. Read it only while choosing a tab or viewing the connection.
function useBrowserStatus(paused: boolean) {
  const [status, setStatus] = useState<Awaited<ReturnType<typeof browserCommand>>>();
  useEffect(() => {
    if (paused) return;
    let closed = false;
    let timer: number;
    async function refresh() {
      const next = await browserCommand('status');
      if (closed) return;
      setStatus(next);
      timer = window.setTimeout(refresh, 2000);
    }
    void refresh();
    return () => { closed = true; clearTimeout(timer); };
  }, [paused]);
  return status;
}

export function ExternalChrome() {
  const [busy, setBusy] = useState(false);
  const [address, setAddress] = useState('127.0.0.1:9222');
  const [failure, setFailure] = useState('');
  const status = useBrowserStatus(busy);
  const connected = status?.address;
  const remote = window.studioBrowserAgent?.connected;
  async function trust(action: 'forget' | 'trust-local', enabled?: boolean) {
    if (busy) return;
    setBusy(true);
    const reply = await browserCommand(action, enabled);
    setFailure(reply.error ?? '');
    setBusy(false);
  }
  async function change() {
    if (busy || !status) return;
    setBusy(true);
    setFailure('');
    const reply = connected ? await browserCommand('disconnect') : await browserCommand('connect', address.trim());
    setFailure(reply.error ?? '');
    setBusy(false);
  }
  return <section class="external-chrome">
    {window.studioBrowserAgent?.canOpen && <>
      <h3>{t('browser_tool.external_chrome.browser_permissions')}</h3>
      <p>{t('browser_tool.external_chrome.leads_can_open_a_page_in')}</p>
      {!remote && <label class="row">
        <input type="checkbox" checked={!!status?.local} disabled={busy || !status} onChange={e => void trust('trust-local', e.currentTarget.checked)} />
        {t('browser_tool.external_chrome.always_allow_agents_to_read_localhost')}
      </label>}
      <div><button class="btn" type="button" disabled={busy} onClick={() => void trust('forget')}>{t('browser_tool.external_chrome.forget_browser_permissions_remembered_saved_site', { remembered: status?.remembered ?? 0 })}</button></div>
    </>}
    {remote ? <p>{t('browser_tool.external_chrome.external_chrome_access_is_available_only')}</p> : <>
    <ol>
      <li>{t('browser.chrome.start')}
        <code>--remote-debugging-port=9222 --user-data-dir=studio-chrome-test</code>
      </li>
      <li>{t('browser.chrome.connect_step')}</li>
      <li>{t('browser.chrome.share_step')}</li>
    </ol>
    <form onSubmit={e => { e.preventDefault(); if (!connected && address.trim()) void change(); }}>
      <label class="field">
        <span class="label">{t('browser.chrome.address')}</span>
        <input class="input mono" autoComplete="off" spellcheck={false} value={connected || address}
          disabled={busy || !!connected} onInput={e => { setAddress(e.currentTarget.value); setFailure(''); }} />
      </label>
      {connected
        ? <button type="button" class="btn" disabled={busy} onClick={() => void change()}>{t('browser.chrome.disconnect')}</button>
        : <button type="submit" class="btn primary" disabled={busy || !status || !address.trim()}>{t('browser.chrome.connect')}</button>}
    </form>
    <p role="status">{t(connected ? 'browser.chrome.connected' : 'browser.chrome.off')}</p>
    <p class="muted">{t('browser.chrome.privacy')}</p>
    </>}
    {(failure || status?.error) && <p class="error" role="alert">{failure || status?.error}</p>}
  </section>;
}

function tabName(tab: BrowserTab) {
  return t(tab.id === 'studio' ? 'browser.tool.studio' : 'browser.tool.chrome', { title: tab.title || tab.url });
}

function TabPicker({ name, close, allow }: { name: string; close: () => void; allow: (tab: BrowserTab) => void }) {
  const status = useBrowserStatus(false);
  const [choice, setChoice] = useState<BrowserTab>();
  const tabs = status?.tabs ?? [];
  const current = tabs.find(tab => tab.id === choice?.id && tab.url === choice.url);
  return <Dialog title={t('browser.tool.title', { name })} onClose={close} closeOnNavigation foot={<>
    <button type="button" class="btn" onClick={close}>{t('browser.tool.cancel')}</button>
    <button type="button" class="btn primary" disabled={!current}
      onClick={() => current && allow(current)}>{t('browser.tool.enable')}</button>
  </>}>
    <p>{t('browser.tool.scope', { name })}</p>
    {status?.error && <p class="error" role="alert">{status.error}</p>}
    {!status ? <p role="status">{t('browser.tool.loading')}</p>
      : !tabs.length ? <p class="muted">{t('browser.tool.empty')}</p>
      : <div class="browser-targets" role="radiogroup" aria-label={t('browser.tool.choose')}>
        {tabs.map(tab => <label key={tab.id}>
          <input type="radio" name="browser-target" checked={current === tab} onChange={() => setChoice(tab)} />
          <span class="col"><bdi>{tabName(tab)}</bdi><bdi class="muted mono">{tab.url}</bdi></span>
        </label>)}
      </div>}
    <p class="muted">{t('browser.tool.limit')}</p>
    {(!status?.address || status.error) && <a class="link" href={href('/settings?section=chrome')}>{t('browser.tool.settings')}</a>}
  </Dialog>;
}

export function BrowserTool({ scope, agentId, name, leadPath }: { scope: SessionScope; agentId: string; name: string; leadPath?: string | undefined }) {
  const [choosing, setChoosing] = useState(false);
  const [pending, setPending] = useState(false);
  const [active, setActive] = useState<BrowserTab>();
  const lifetime = useRef<AbortController | undefined>(undefined);
  const listener = useRef<ReturnType<typeof listenForTabs> | undefined>(undefined);
  const [manual, setManual] = useState(false);
  useEffect(() => {
    if (manual || !leadPath || !window.studioBrowserAgent?.canOpen || !window.studioBrowser) return;
    const watching = listenForTabs(scope, agentId, name, leadPath, setActive);
    listener.current = watching;
    return () => { listener.current = undefined; watching.unmount(); };
  }, [scope, agentId, name, leadPath, manual]);
  function stop() {
    listener.current?.stop();
    lifetime.current?.abort();
    lifetime.current = undefined;
    setPending(false);
    setActive(undefined);
  }
  useLayoutEffect(() => {
    window.addEventListener('pagehide', stop);
    return () => {
      window.removeEventListener('pagehide', stop);
      lifetime.current?.abort();
    };
  }, [scope, agentId]);

  async function allow(tab: BrowserTab) {
    if (lifetime.current) return;
    listener.current?.stop();
    setManual(true);
    setChoosing(false);
    setPending(true);
    const controller = new AbortController();
    lifetime.current = controller;
    const message = await shareBrowser(scope, agentId, name, tab.id, controller.signal, () => {
      setActive(tab);
      setPending(false);
    });
    if (controller.signal.aborted || !scope.isCurrent()) return;
    stop();
    setManual(false);
    if (message) toast(message, 'warn');
  }

  if (active || pending) return <button type="button" class="btn sm warn" onClick={() => { stop(); setManual(false); }}
    title={active ? t('browser.tool.active', { name, tab: tabName(active) }) : t('browser.tool.pending')}>
    <Icon name="square" size={12} />{t(active ? 'browser.tool.stop' : 'browser.tool.cancel')}
  </button>;
  return <>
    <button type="button" class="btn sm" aria-haspopup="dialog" onClick={() => setChoosing(true)}>
      <Icon name="monitor" size={14} />{t('browser.tool.button')}
    </button>
    {choosing && <TabPicker name={name} close={() => setChoosing(false)} allow={allow} />}
  </>;
}
