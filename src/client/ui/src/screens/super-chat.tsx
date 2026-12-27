import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { Terminal } from '@xterm/xterm';
import type { ViewTool } from './super-chat-view';
import { copySelection } from './super-chat-selection';
import { Icon, persist, remember } from '../lib';
import { captureSession } from '../server/sync';
import { serviceSettings, settingsOffered } from '../server/settings';
import * as terminals from '../server/terminals';
import { t } from '../texts';
import type { State } from '../types';
import { endOwnerChat, isOwnerChat, OwnerChatTerminal, ownerChatPrefix } from './terminal';

const sessionId = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Never take a command from the URL, transcript, terminal name or server.
// A UUID is the only variable argument. Without one the CLI shows its picker.
function launchCommand(claude: boolean, resume: boolean, id: string) {
  if (!resume) return claude ? 'claude' : 'codex';
  if (id && !sessionId.test(id)) return '';
  if (claude) return id ? 'claude --resume ' + id : 'claude --resume';
  return id ? 'codex resume ' + id : 'codex resume --all';
}

// These variables are prepared by the local shell keeper. The server
// supplies no executable, path, argument or command text.
function withViewTool(command: string, tool: ViewTool): string {
  if (!tool) return command;
  if (command.startsWith('claude')) return command + (tool === 'cmd' ? ' --mcp-config "%STUDIO_VIEW_CLAUDE%"' : ' --mcp-config "$STUDIO_VIEW_CLAUDE"');
  return (tool === 'cmd' ? 'codex -c "%STUDIO_VIEW_CODEX%"' : 'codex -c "$STUDIO_VIEW_CODEX"') + command.slice(5);
}

export function SuperChat({ s, active, visible }: { s: State; active: boolean; visible: boolean }) {
  const [share, sharePage] = useState(() => persist('superChatSharePage', true) === true);
  const [client, choose] = useState('');
  const [claude, setClaude] = useState(false);
  const [resume, setResume] = useState(true);
  const [session, setSession] = useState('');
  const [selected, select] = useState('');
  const [gap, setGap] = useState('');
  const [selection, setSelection] = useState<Terminal>();
  const [ending, confirmEnd] = useState('');
  const [pending, wait] = useState(false);
  const [failure, fail] = useState('');
  const starting = useRef<{ id: string; command: string } | undefined>(undefined);
  const machines = s.machines.filter((m) => m.status !== 'pairing');
  const runnerId = client || machines.find((m) => m.status === 'online')?.id || '';
  const machine = machines.find((m) => m.id === runnerId);
  const command = launchCommand(claude, resume, session.trim());
  const rows = terminals.terminalList();
  const sessions = rows?.filter((x) => isOwnerChat(x) && x.state === terminals.TerminalState.OPEN);
  const current = sessions?.find((x) => x.id === selected);
  const settings = settingsOffered() ? serviceSettings() : undefined;
  const blocked = !!settings && !settings.settings.terminalsEnabled;
  useLayoutEffect(() => {
    if (active && !client && runnerId) choose(runnerId);
  }, [active, client, runnerId]);
  const busy = useRef(false);
  const generation = useRef(0);
  useLayoutEffect(() => () => {
    generation.current++;
    starting.current = undefined;
  }, [active]);
  async function launch() {
    const scope = captureSession();
    if (!scope || !active || !rows || blocked || !command || machine?.status !== 'online' || busy.current) return;
    const attempt = generation.current;
    busy.current = true;
    wait(true);
    fail('');
    try {
      const name = ownerChatPrefix + (claude ? 'Claude' : 'Codex') + ' · ' + crypto.getRandomValues(new Uint32Array(1))[0]!.toString(16);
      const terminal = await terminals.openTerminal({ runnerId }, name, 96, 32);
      if (!scope.isCurrent() || generation.current !== attempt) return;
      if (!terminal || terminal.runnerId !== runnerId || terminal.agentId || terminal.name !== name ||
        terminal.place?.place.case !== 'runnerId' || terminal.place.place.value !== runnerId || rows.some((x) => x.id === terminal.id)) {
        fail(t('super.failed'));
        return;
      }
      starting.current = { id: terminal.id, command };
      select(terminal.id);
    } catch (error) {
      if (scope.isCurrent()) fail(terminals.failure(error));
    } finally {
      busy.current = false;
      wait(false);
    }
  }
  if (blocked) return <p class="studio-setup">{t('super.disabled')}</p>;
  if (current) return <>
    <div class="row studio-workspace">
      <button class="btn sm" onClick={() => { starting.current = undefined; confirmEnd(''); select(''); }}>{t('super.sessions')}</button>
      <span class="grow truncate">{current.name}</span>
      <strong class="truncate">{machines.find((m) => m.id === current.runnerId)?.name}</strong>
      {gap === current.id && <span role="img" class="faint" aria-label={t('terminals.output_lost')} title={t('terminals.output_lost')}>
        <Icon name="history" size={15} />
      </span>}
      <button type="button" class={share ? 'icon-btn sm primary-text' : 'icon-btn sm'} aria-pressed={share}
        aria-label={t('super.share_page')} title={share ? t('super.page_on') : t('super.page_off')} onClick={() => { remember('superChatSharePage', !share); sharePage(!share); }}>
        <Icon name="monitor" size={15} />
      </button>
      <button type="button" class="icon-btn sm" disabled={!selection} aria-label={t('super.copy')} title={t('super.copy')}
        onMouseDown={e => e.preventDefault()} onClick={() => selection && copySelection(selection)}>
        <Icon name="copy" size={15} />
      </button>
      {ending === current.id ? <>
        <button class="btn sm" onClick={() => confirmEnd('')}>{t('addons.page.cancel')}</button>
        <button class="btn sm" disabled={pending} onClick={async () => {
          wait(true);
          try { await endOwnerChat(current.id); select(''); fail(''); }
          catch (error) { fail(terminals.failure(error)); }
          finally { wait(false); confirmEnd(''); }
        }}>{t('super.stop')}</button>
      </> : <button class="btn sm" onClick={() => confirmEnd(current.id)}>{t('terminal.terminal_tab.close_session')}</button>}
    </div>
    {failure && <p role="alert">{failure}</p>}
    {active && <OwnerChatTerminal onGap={setGap} onSelection={setSelection} visible={visible} key={current.id} terminal={current} s={s} share={share} takeCommand={(tool) => {
      const next = starting.current;
      starting.current = undefined;
      return next?.id === current.id ? withViewTool(next.command, tool) : undefined;
    }} />}
  </>;
  return <div class="studio-setup">
    <h3>{t('super.title')}</h3>
    <p>{t('super.explain')}</p>
    <fieldset disabled={pending}>
      <label class="field"><span class="label">{t('chat.aside.machine')}</span>
        <select class="select" value={runnerId} onChange={(e) => choose(e.currentTarget.value)}>
          {!machine && <option disabled value={runnerId}>{t('chats.global.missing')}</option>}
          {machines.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}</option>)}
        </select>
      </label>
      <label class="field"><span class="label">{t('repositories.page.harness')}</span>
        <select class="select" value={claude ? 'claude' : 'codex'} onChange={(e) => { setClaude(e.currentTarget.value === 'claude'); setSession(''); }}>
          <option value="codex">{t('super_chat.super_chat.codex')}</option><option value="claude">{t('super_chat.super_chat.claude_code')}</option>
        </select>
      </label>
      <label class="field"><span class="label">{t('super.action')}</span>
        <select class="select" value={resume ? 'resume' : 'new'} onChange={(e) => setResume(e.currentTarget.value === 'resume')}>
          <option value="resume">{t('super.resume')}</option><option value="new">{t('chats.new')}</option>
        </select>
      </label>
      {resume && <label class="field super-wide"><span class="label">{t('super.id')}</span>
        <input class="input" autoComplete="off" spellcheck={false} value={session} placeholder={t('super.picker')}
          onInput={(e) => setSession(e.currentTarget.value)} />
      </label>}
      <button type="button" class="btn primary super-wide" disabled={!rows || !command || machine?.status !== 'online'} onClick={() => void launch()}>
        <Icon name="square-terminal" size={16} />{pending ? t('chats.starting') : t('super.open', { machine: machine?.name ?? '' })}
      </button>
    </fieldset>
    {(!command || failure) && <p role="alert" class="error-text">{!command ? t('super.invalid') : failure}</p>}
    {!!sessions?.length && <div class="studio-history">
      <h3>{t('super.sessions')}</h3>
      {sessions.map((x) => <button class="studio-history-row" key={x.id} disabled={pending} onClick={() => { starting.current = undefined; fail(''); select(x.id); }}>
        <span class="truncate">{x.name}</span><span class="muted truncate">{machines.find((m) => m.id === x.runnerId)?.name}</span>
      </button>)}
    </div>}
  </div>;
}
