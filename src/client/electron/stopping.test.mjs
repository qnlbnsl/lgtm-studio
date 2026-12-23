import assert from 'node:assert/strict';
import { test } from 'node:test';
import { finishFirst } from './stopping.mjs';

function boxes() {
  const shown = [];
  return { shown, showMessageBox(options) {
    const answer = Promise.withResolvers();
    shown.push({ ...options, answer: response => answer.resolve({ response }) });
    options.signal?.addEventListener('abort', () => answer.resolve({ response: options.cancelId }));
    return answer.promise;
  } };
}
const turn = () => new Promise(setImmediate);

test('a clean exit lists what still runs and ends by itself', async () => {
  const dialog = boxes(), done = Promise.withResolvers();
  let waiting;
  const result = finishFirst({ dialog, title: 'Studio', finish(options) { waiting = options.waiting; return done.promise; } });
  waiting(['Agent “Builder”']);
  await turn();
  assert.equal(dialog.shown.at(-1).detail, 'Agent “Builder”');
  waiting(['Agent “Builder”']);
  await turn();
  const count = dialog.shown.length;
  waiting([]);
  await turn();
  assert.equal(dialog.shown.length, count + 1);
  done.resolve();
  assert.equal(await result, true);
});

test('the person can stop now or keep the work while a handoff is slow', async () => {
  for (const [response, expected] of [[0, false], [1, true]]) {
    const dialog = boxes();
    let ended;
    const result = finishFirst({ dialog, title: 'Studio', finish: ({ signal }) => new Promise((_resolve, reject) => {
      signal.addEventListener('abort', () => { ended = true; reject(signal.reason); });
    }) });
    await turn();
    dialog.shown[0].answer(response);
    assert.equal(await result, expected);
    assert.equal(ended, true);
  }
});

test('an unconfirmed handoff never stops the work without an answer', async () => {
  for (const [response, expected] of [[0, false], [1, true]]) {
    const dialog = boxes();
    const result = finishFirst({ dialog, title: 'Studio', finish: async () => { throw new Error('private-fixture-value'); } });
    await turn(); await turn();
    const last = dialog.shown.at(-1);
    assert.match(last.message, /could not confirm/);
    assert.doesNotMatch(JSON.stringify(last), /private-fixture-value/);
    last.answer(response);
    assert.equal(await result, expected);
  }
});
