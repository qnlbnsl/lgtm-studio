// @vitest-environment node
import { expect, test } from 'vitest';
import { SaveQueue, sameIntent, type Intent } from '../src/screens/home/saves.ts';

const scope = { repositoryIds: [], kinds: [] };
const layout = (...widgets: string[]): Intent => ({ placements: widgets.map((widget) => ({ widget, size: 'M' })), scope });

function rig() {
  const sent: Intent[] = [];
  const answers: { resolve: () => void; reject: (e: unknown) => void }[] = [];
  const failures: unknown[] = [];
  let server: Intent | undefined = layout('a', 'b');
  const queue = new SaveQueue({
    send: (intent) => { sent.push(intent); return new Promise<void>((resolve, reject) => answers.push({ resolve, reject })); },
    saved: () => server,
    changed: () => {},
    failed: (error) => failures.push(error),
  });
  const flush = () => new Promise((resolve) => setTimeout(resolve, 0));
  return { queue, sent, answers, failures, flush, setServer: (next: Intent) => { server = next; queue.arrived(next); } };
}

test('two intents compare by order, size and scope', () => {
  expect(sameIntent(layout('a', 'b'), layout('a', 'b'))).toBe(true);
  expect(sameIntent(layout('a', 'b'), layout('b', 'a'))).toBe(false);
  expect(sameIntent(layout('a'), { ...layout('a'), scope: { repositoryIds: ['r'], kinds: [] } })).toBe(false);
  expect(sameIntent(undefined, undefined)).toBe(true);
  expect(sameIntent(layout('a'), undefined)).toBe(false);
});

test('an edit made during a save waits, and only the latest waiting edit is sent', async () => {
  const { queue, sent, answers, flush } = rig();
  queue.edit(layout('b', 'a'));
  queue.edit(layout('a'));
  queue.edit(layout('a', 'c'));
  expect(sent).toEqual([layout('b', 'a')]);
  expect(queue.draft).toEqual(layout('a', 'c'));
  answers[0]!.resolve();
  await flush();
  expect(sent).toEqual([layout('b', 'a'), layout('a', 'c')]);
  expect(queue.busy).toBe(true);
});

test('the draft ends when the watch brings the saved layout, before or after the answer', async () => {
  const { queue, answers, flush, setServer } = rig();
  queue.edit(layout('b', 'a'));
  setServer(layout('b', 'a'));
  expect(queue.draft).toEqual(layout('b', 'a'));
  answers[0]!.resolve();
  await flush();
  expect(queue.draft).toBeUndefined();

  queue.edit(layout('a'));
  answers[1]!.resolve();
  await flush();
  expect(queue.draft).toEqual(layout('a'));
  setServer(layout('a'));
  expect(queue.draft).toBeUndefined();
});

test('a layout saved later elsewhere is not masked by an answered draft', async () => {
  const { queue, answers, flush, setServer } = rig();
  queue.edit(layout('b', 'a'));
  answers[0]!.resolve();
  await flush();
  setServer(layout('z'));
  expect(queue.draft).toBeUndefined();
});

test('a watch copy during a save does not end the draft, and a late answer does not drop a newer edit', async () => {
  const { queue, sent, answers, failures, flush, setServer } = rig();
  queue.edit(layout('b', 'a'));
  setServer(layout('x'));
  expect(queue.draft).toEqual(layout('b', 'a'));
  queue.edit(layout('c'));
  // The first save fails after the newer edit; the newer edit is still sent and kept.
  answers[0]!.reject(new Error('refused'));
  await flush();
  expect(failures).toEqual([]);
  expect(sent.at(-1)).toEqual(layout('c'));
  expect(queue.draft).toEqual(layout('c'));
  answers[1]!.reject(new Error('refused'));
  await flush();
  expect(failures).toHaveLength(1);
  expect(queue.draft).toBeUndefined();
  expect(queue.busy).toBe(false);
});

test('the save queue distinguishes custom dimensions even within a single preset', () => {
  const custom = (columns: number, height: number) => ({ placements: [{ widget: 'a', size: 'M', columns, height }], scope });
  expect(sameIntent(custom(0, 0), layout('a'))).toBe(true);
  expect(sameIntent(custom(8, 270), custom(9, 270))).toBe(false);
  expect(sameIntent(custom(9, 270), custom(9, 380))).toBe(false);
});
