// The harnesses LGTM Studio can add to a machine, and the dialog that installs one.
// The list was read on 2026-11-24 from the public registry of the Agent Client Protocol (ACP),
// https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json. Each entry is in the
// registry and is named by at least two of the registry's agent list, T3 Code and Herdr.
// Claude Code and Codex are not here, because the engine ships them.
import { useState } from 'preact/hooks';
import { Icon, cx, update, live, store } from '../lib';
import { machineOf } from '../data';
import * as act from '../actions';
import { Dialog, registerDialog, Menu, CodeBox } from '../ui';
import type { State, DialogState } from '../types';
import { t } from '../texts';

export interface Supported {
  name: string; version: string; licence: string; site: string;
  /** An npm package, or an archive the publisher serves. */
  from: 'npm' | 'archive'; source: string; sha256?: string; sha512?: string;
  /** The command the engine starts for the Agent Client Protocol. */
  run: string;
}
export const SUPPORTED: Record<string, Supported> = {
  antigravity: {
    name: t('harness_catalog.harness_names.antigravity_cli'), version: '1.5.23', licence: 'Proprietary', site: 'https://antigravity.google/cli',
    from: 'archive', source: 'https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.23-4790387785728000/linux-x64/cli_linux_x64.tar.gz',
    sha512: 'cc4e39f1b45ea810ffebb0616d0d411202462429078fc95bd70ca944f6d9845c55b07c2a768107b19460aa8b7cdd83ec6894d050d43eba56dcee36414ca88397',
    run: 'agy acp --disable-telemetry --sandbox',
  },
  cursor: { name: t('harness_catalog.harness_names.cursor'), version: '2026.11.22', licence: 'Proprietary', site: 'https://cursor.com/docs/cli/acp', from: 'archive', source: 'https://downloads.cursor.com/lab/2026.11.22-e9042b2/linux/x64/agent-cli-package.tar.gz', run: 'cursor-agent acp' },
  opencode: { name: t('harness_catalog.harness_names.opencode'), version: '2.4.1', licence: 'MIT', site: 'https://opencode.ai', from: 'archive', source: 'https://github.com/anomalyco/opencode/releases/download/v2.4.1/opencode-linux-x64.tar.gz', sha256: '9ddd18e3faf64eaeccf6a0fcbc96a5c7a14520ae5fd5b61e5be51d894f478b47', run: 'opencode acp' },
  copilot: { name: t('harness_catalog.harness_names.github_copilot'), version: '1.0.115', licence: 'Proprietary', site: 'https://github.com/features/copilot/cli/', from: 'npm', source: '@github/copilot@1.0.115', run: 'copilot --acp' },
  pi: { name: t('harness_catalog.harness_names.pi'), version: '0.0.35', licence: 'MIT', site: 'https://github.com/svkozak/pi-acp', from: 'npm', source: 'pi-acp@0.0.35', run: 'pi-acp' },
  kiro: { name: t('harness_catalog.harness_names.kiro_cli'), version: '3.0.0', licence: 'Proprietary', site: 'https://kiro.dev/docs/cli/acp/', from: 'archive', source: 'https://prod.download.cli.kiro.dev/stable/3.0.0/kirocli-x86_64-linux.tar.gz', sha256: '2ebb8688b84765e4baf46d6e28b3e79780e7724e198591c22d0528d03a88a282', run: 'kiro-cli acp --agent-engine=v3' },
  grok: { name: t('harness_catalog.harness_names.grok_build'), version: '1.0.93', licence: 'Proprietary', site: 'https://x.ai/cli', from: 'npm', source: '@xai-official/grok@1.0.93', run: 'grok agent stdio' },
  amp: { name: t('harness_catalog.harness_names.amp'), version: '0.13.0', licence: 'Apache-2.0', site: 'https://github.com/tao12345666333/amp-acp', from: 'archive', source: 'https://github.com/tao12345666333/amp-acp/releases/download/v0.13.0/amp-acp-linux-x86_64.tar.gz', sha256: '205c819383b6fd389b408120ebea9cdde5c2957530b5ce4ebc912998d4118f8b', run: 'amp-acp' },
};

/** The supported harnesses that are not on the machine. */
export const addable = (s: State): [string, Supported][] =>
  Object.entries(SUPPORTED).filter(([id]) => !s.harnessCatalog[id]?.installed && s.ui.installing !== id);

/** The commands the server runs to install a harness, as the dialog shows them. */
export function installCommands(id: string, x: Supported): string[] {
  const dir = `~/.local/share/lgtm/harnesses/${id}`;
  if (x.from === 'npm') return [`npm install --prefix ${dir} --ignore-scripts ${x.source}`];
  const file = x.source.split('/').pop()!;
  const checksum = x.sha512 ?? x.sha256;
  const check = x.sha512 ? 'sha512sum' : 'sha256sum';
  return [
    `curl --fail --location --output ${file} ${x.source}`,
    ...(checksum ? [`echo "${checksum}  ${file}" | ${check} --check`] : []),
    file.endsWith('.zip') ? `unzip ${file} -d ${dir}` : `tar --extract --file ${file} --directory ${dir}`,
  ];
}

function install(id: string) {
  if (store.state.server.repositoryMode) return;
  const x = SUPPORTED[id]!;
  update((st) => { st.ui.installing = id; });
  act.sampleLater(() => update((st) => {
    const base = st.harnessCatalog[id] || { name: x.name, models: [], efforts: [], noEffort: [], runMode: 'ACP' };
    st.harnessCatalog[id] = { ...base, installed: true, version: x.version };
    const m = st.machines.find((y) => y.role === 'master') || st.machines[0]; if (m) { m.harnesses ||= {}; m.harnesses[id] = x.version; }
    st.ui.installing = null;
  }), 2200);
}

/** "Add harness": the supported harnesses that are not on the machine. Choosing one asks first. */
export function AddHarness({ s }: { s: State }) {
  const list = addable(s);
  if (live.on || s.server.repositoryMode || !list.length) return null;
  return <Menu class="btn" label={t('harness_catalog.add_harness.add_harness')} width={240} disabled={!!s.ui.installing} trigger={<><Icon name="plus" size={14} /><span>{t('harness_catalog.add_harness.add_harness')}</span></>}
    items={[{ heading: t('harness_catalog.add_harness.supported_harnesses') }, ...list.map(([id, x]) => ({ label: x.name, onSelect: () => act.openDialog({ type: 'install-harness', id }) }))]} />;
}

/**
 * The agents of the ACP registry that are not on the machine, each with "Add", and a custom ACP agent, as the owner decided
 * on 2026-12-07: a screen that sets up agents offers every ACP agent and a custom command, never a fixed short list. The
 * guided first run shows it under the agents found on the machine.
 */
export function AgentRegistry({ s }: { s: State }) {
  if (live.on || s.server.repositoryMode) return null;
  const list = addable(s);
  const busy = !!s.ui.installing;
  return <>
    {list.length > 0 && <>
      <p class="gs-sect">{t('harness_catalog.registry.more')}</p>
      <ul class="auth-options auth-harnesses" aria-label={t('harness_catalog.registry.more')}>
        {list.map(([id, x]) => <li key={id} class="auth-option">
          <div class="auth-h">
            <span class="grow"><b>{x.name}</b><small>{t(x.from === 'npm' ? 'harness_catalog.registry.npm' : 'harness_catalog.registry.download', { version: x.version, licence: x.licence })}</small></span>
            <button type="button" class="btn sm" disabled={busy} aria-label={t('harness_catalog.registry.add_name', { name: x.name })}
              onClick={() => act.openDialog({ type: 'install-harness', id })}><Icon name="plus" size={14} /><span>{t('harness_catalog.registry.add')}</span></button>
          </div>
        </li>)}
      </ul>
    </>}
    <p class="gs-sect">{t('harness_catalog.registry.your_own')}</p>
    <ul class="auth-options auth-harnesses" aria-label={t('harness_catalog.registry.your_own')}>
      <li class="auth-option">
        <div class="auth-h">
          <span class="grow"><b>{t('harness_catalog.custom.title')}</b><small>{t('harness_catalog.custom.text')}</small></span>
          <button type="button" class="btn sm" disabled={busy} onClick={() => act.openDialog({ type: 'custom-acp-agent' })}>
            <Icon name="plus" size={14} /><span>{t('harness_catalog.custom.add')}</span>
          </button>
        </div>
      </li>
    </ul>
    <p class="gs-hint">{t('harness_catalog.registry.source')}</p>
  </>;
}

/** Adds a custom ACP agent to the sample machine. It starts as the command with its arguments and needs no sign-in. */
function CustomAgent({ s }: { s: State }) {
  const m = s.machines.find((y) => y.role === 'master') || machineOf(s, 'studio');
  const [name, setName] = useState('');
  const [command, setCommand] = useState('');
  const [args, setArgs] = useState('');
  const [tried, setTried] = useState(false);
  const nameError = !name.trim() ? t('harness_catalog.custom.name_empty') : '';
  const commandError = !command.trim() ? t('harness_catalog.custom.command_empty') : '';
  const submit = () => {
    setTried(true);
    if (nameError || commandError || store.state.server.repositoryMode) return;
    // A harness name is at most 32 bytes in the contract, so the identifier keeps a short part of the name.
    const base = 'custom-' + act.slug(name).slice(0, 20).replace(/-$/, '');
    let id = base;
    for (let n = 2; store.state.harnessCatalog[id]; n++) id = `${base}-${n}`;
    update((st) => {
      st.harnessCatalog[id] = { name: name.trim(), models: [], efforts: [], noEffort: [], runMode: 'ACP', installed: true, version: null, custom: { command: command.trim(), args: args.trim() } };
    });
    act.closeDialog();
    act.toast(t('harness_catalog.custom.added', { name: name.trim() }));
  };
  const field = (id: string, label: string, value: string, set: (v: string) => void, error: string, mono: boolean, hint?: string) => <div class="field">
    <label for={id}>{label}</label>
    <input id={id} class={cx('input', mono && 'mono', tried && error && 'invalid')} value={value} spellcheck={false} autocapitalize="off" autocomplete="off"
      aria-invalid={tried && !!error} aria-describedby={id + '-note'} onInput={(e) => set(e.currentTarget.value)} />
    {tried && error ? <span id={id + '-note'} class="error" role="alert">{error}</span> : hint ? <span id={id + '-note'} class="hint">{hint}</span> : null}
  </div>;
  return <Dialog title={t('harness_catalog.custom.dialog_title')} onClose={act.closeDialog} onSubmit={submit} foot={<>
      <button type="button" class="btn" onClick={act.closeDialog}>{t('harness_catalog.install_harness.cancel')}</button>
      <button type="submit" class="btn primary">{t('harness_catalog.custom.submit')}</button>
    </>}>
    <p class="muted" style="margin:0">{t('harness_catalog.custom.lede')}</p>
    {field('custom-agent-name', t('harness_catalog.custom.name'), name, setName, nameError, false)}
    {field('custom-agent-command', t('harness_catalog.custom.command_on', { machine: m?.name ?? '' }), command, setCommand, commandError, true, t('harness_catalog.custom.command_hint'))}
    {field('custom-agent-args', t('harness_catalog.custom.arguments'), args, setArgs, '', true)}
  </Dialog>;
}
registerDialog('custom-acp-agent', CustomAgent);

function InstallHarness({ s, d }: { s: State; d: DialogState }) {
  const id: string = d.id; const x = SUPPORTED[id]!;
  const m = s.machines.find((y) => y.role === 'master') || machineOf(s, 'studio');
  return <Dialog title={t('harness_catalog.install_harness.install_name', { name: x.name })} onClose={act.closeDialog} onSubmit={() => { act.closeDialog(); install(id); }} foot={<>
      <button type="button" class="btn" onClick={act.closeDialog}>{t('harness_catalog.install_harness.cancel')}</button>
      <button type="submit" class="btn primary">{t('harness_catalog.install_harness.install_on_name', { name: m?.name })}</button>
    </>}>
    <dl class="dl hc-facts">
      <dt>{t('harness_catalog.install_harness.version')}</dt><dd class="num">{x.version}</dd>
      <dt>{t('harness_catalog.install_harness.publisher_s_page')}</dt><dd><a class="link" href={x.site} target="_blank" rel="noreferrer">{x.site.replace(/^https:\/\//, '')}</a></dd>
      <dt>{t('harness_catalog.install_harness.licence')}</dt><dd>{x.licence}</dd>
      <dt>{t('harness_catalog.install_harness.checksum')}</dt><dd>{x.from === 'npm' ? t('harness_catalog.install_harness.checked_by_npm') : x.sha512 ? t('harness_catalog.install_harness.sha_512_published') : x.sha256 ? t('harness_catalog.install_harness.sha_256_published') : <span class="warn-text">{t('harness_catalog.install_harness.not_published')}</span>}</dd>
      <dt>{t('harness_catalog.install_harness.starts_as')}</dt><dd class="mono">{x.run}</dd>
    </dl>
    <CodeBox text={installCommands(id, x).join('\n')} label={t('harness_catalog.install_harness.install_commands')} />
  </Dialog>;
}
registerDialog('install-harness', InstallHarness);
