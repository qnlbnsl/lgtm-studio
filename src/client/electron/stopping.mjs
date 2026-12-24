// The three answers to a request that ends work on this computer. Clean exit asks for handoffs
// first, and the person decides again when one takes too long.

/** Resolves 'cancel', 'clean' or 'stop'. */
export async function askStop({ dialog, title, message, detail }) {
  const { response } = await dialog.showMessageBox({
    type: 'warning', title, message, detail,
    buttons: ['Cancel', 'Clean exit', 'Stop now'], defaultId: 0, cancelId: 0, noLink: true,
  });
  return ['cancel', 'clean', 'stop'][response] ?? 'cancel';
}

/** Runs `finish` and resolves true when the work may stop, or false when the person keeps it. */
export async function finishFirst({ dialog, title, finish }) {
  const ending = new AbortController();
  let names = [], box, outcome;
  const finished = finish({ signal: ending.signal, waiting(next) {
    if (next.join() === names.join()) return;
    names = next;
    // A message box cannot change its text, so a new list opens a new one.
    box?.abort();
  } }).then(() => 'finished', () => 'failed').then(result => { outcome = result; box?.abort(); });
  try {
    while (!outcome) {
      box = new AbortController();
      const { signal } = box;
      const { response } = await dialog.showMessageBox({
        type: 'info', title, message: 'Waiting for handoffs', signal,
        detail: names.length ? names.join('\n') : 'Checking the work on this computer.',
        buttons: ['Cancel', 'Stop now'], defaultId: 0, cancelId: 0, noLink: true,
      });
      if (!signal.aborted) return response === 1;
    }
    if (outcome === 'finished') return true;
    const { response } = await dialog.showMessageBox({
      type: 'warning', title, message: 'Studio could not confirm every handoff',
      detail: names.join('\n'), buttons: ['Cancel', 'Stop now'], defaultId: 0, cancelId: 0, noLink: true,
    });
    return response === 1;
  } finally {
    ending.abort();
    await finished;
  }
}
