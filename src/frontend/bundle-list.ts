// The list of the built website's files. A desktop app keeps a copy of the website and uses this list to learn
// what changed. It checks each file against its hash before it serves the file.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

export const BUNDLE_LIST = 'bundle.json';

export interface BundleList { format: 1; files: { path: string; sha256: string; bytes: number }[] }

/** Every file under `dir`, by path. The list leaves out itself and any name that starts with a dot. */
export function bundleList(dir: string): BundleList {
  const files: BundleList['files'] = [];
  const walk = (folder: string, prefix: string): void => {
    for (const entry of readdirSync(folder, { withFileTypes: true })) {
      if (entry.name.startsWith('.')) continue;
      const path = prefix + entry.name;
      if (entry.isDirectory()) walk(join(folder, entry.name), path + '/');
      else if (entry.isFile() && path !== BUNDLE_LIST) {
        const content = readFileSync(join(folder, entry.name));
        files.push({ path, sha256: createHash('sha256').update(content).digest('hex'), bytes: content.length });
      }
    }
  };
  walk(dir, '');
  files.sort((a, b) => (a.path < b.path ? -1 : 1));
  return { format: 1, files };
}

export function writeBundleList(dir: string): void {
  writeFileSync(join(dir, BUNDLE_LIST), JSON.stringify(bundleList(dir)) + '\n');
}
