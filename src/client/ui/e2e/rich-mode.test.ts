import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

test('Rich requires a mode and inert mode accepts no action properties', () => {
  const scratch = mkdtempSync(join(tmpdir(), 'lgtm-rich-mode-'));
  try {
    symlinkSync(fileURLToPath(new URL('../node_modules', import.meta.url)), join(scratch, 'node_modules'), 'dir');
    const project = join(scratch, 'tsconfig.json');
    writeFileSync(project, JSON.stringify({
      extends: fileURLToPath(new URL('../tsconfig.json', import.meta.url)),
      files: [fileURLToPath(new URL('./fixtures/rich-mode.tsx', import.meta.url))],
    }));
    // The compiler runs through Node itself, as the typecheck script does. A pnpm run refuses
    // a worktree whose node_modules is a symbolic link to the main checkout's.
    const tsc = fileURLToPath(new URL('../node_modules/typescript/bin/tsc', import.meta.url));
    const result = spawnSync(process.execPath, [tsc, '--noEmit', '--project', project], {
      cwd: fileURLToPath(new URL('../', import.meta.url)),
      encoding: 'utf8',
      timeout: 30_000,
    });
    expect(result.error).toBeUndefined();
    expect(result.status, result.stdout + result.stderr).toBe(0);
  } finally {
    rmSync(scratch, { recursive: true });
  }
});
