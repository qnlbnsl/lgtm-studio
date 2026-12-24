// The harnesses LGTM Studio can add to a machine.
// The list was read on 2026-11-24 from the public registry of the Agent Client Protocol (ACP),
// https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json. Each entry is in the
// registry and is named by at least two of the registry's agent list, T3 Code and Herdr.
// Claude Code and Codex are not here, because the engine ships them.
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
