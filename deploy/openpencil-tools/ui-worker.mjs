// A runner grants access only to this job directory and the installed bundle.
// No checkout name or command supplied by a project reaches the process.
import { createInterface } from 'node:readline';
import { steps } from './ui-open.mjs';

const input = createInterface({ input: process.stdin, crlfDelay: Infinity });
let open = false;
for await (const command of input) {
  if (!open) {
    if (!['new','load','reopen'].includes(command)) throw Error('Expected a drawing.');
    await steps.open(command === 'load' ? 'document.fig' : command === 'reopen' ? 'edited.fig' : undefined);
    open = true;
    process.stdout.write('{}\n');
    continue;
  }
  if (command !== 'run' && command !== 'confirm') throw Error('Unexpected drawing operation.');
  const result = await steps[command]('.');
  globalThis.gc?.();
  process.stdout.write(JSON.stringify({ ...result, memory:process.memoryUsage.rss() })+'\n');
  if (result?.saved || result?.spent) break;
}
