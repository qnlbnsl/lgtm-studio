// The file has a deliberately smaller surface than the settings watch. Build
// the same plain object on both paths, even if the contract later gains fields.
import { t } from '../texts';
import type { PortableSetup } from '@lgtm/api/settings';

export interface SetupFile {
  version: number;
  siteCheckIntervalSeconds: number;
  checklist: {
    harnesses: string[];
    repositories: { letters: string; tracked: boolean }[];
  };
}

const builtins = new Set(['claude', 'codex', 'cursor', 'antigravity', 'opencode']);
const invalid = () => new Error(t('setup.invalid_file'));

function project(setup: SetupFile | PortableSetup): SetupFile {
  const { version, siteCheckIntervalSeconds, checklist } = setup;
  if (version !== 1 || !Number.isInteger(siteCheckIntervalSeconds) || siteCheckIntervalSeconds < 5 ||
      siteCheckIntervalSeconds > 120 || !checklist) throw invalid();
  const { harnesses, repositories } = checklist;
  if (!Array.isArray(harnesses) || harnesses.length > builtins.size ||
      harnesses.some(id => !builtins.has(id)) || new Set(harnesses).size !== harnesses.length ||
      !Array.isArray(repositories) || repositories.length > 1024) throw invalid();
  const codes = new Set<string>();
  const rows = repositories.map(({ letters, tracked }) => {
    if (typeof letters !== 'string' || !/^[A-Z0-9]{2}[A-Z]{0,4}$/.test(letters) ||
        codes.has(letters) || typeof tracked !== 'boolean') throw invalid();
    codes.add(letters);
    return { letters, tracked };
  });
  return { version, siteCheckIntervalSeconds, checklist: { harnesses: [...harnesses], repositories: rows } };
}

export function downloadSetup(setup: PortableSetup): void {
  const file = new Blob([JSON.stringify(project(setup)) + '\n'], { type: 'application/json' });
  const url = URL.createObjectURL(file);
  const link = document.createElement('a');
  link.href = url;
  link.download = 'studio-setup.json';
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export async function readSetup(file: File): Promise<SetupFile> {
  if (!file.size || file.size > 64 * 1024) throw invalid();
  const text = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer());
  const raw = JSON.parse(text) as SetupFile;
  const setup = project(raw);
  // All valid names and values are ASCII without whitespace. Compare the
  // original with its round trip to reject duplicate keys and ambiguous numbers.
  // Check shapes separately so key order is immaterial and no extra field passes.
  if (Object.keys(raw).length !== 3 || Object.keys(raw.checklist).length !== 2 ||
      raw.checklist.repositories.some(row => Object.keys(row).length !== 2) ||
      text.replace(/[ \t\r\n]/g, '') !== JSON.stringify(raw)) throw invalid();
  return setup;
}
