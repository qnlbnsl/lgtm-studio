import type { DescMessage, DescMethodServerStreaming, MessageInitShape, MessageShape } from '@bufbuild/protobuf';
import type { ConnectRouter } from '@connectrpc/connect';
import { WorkService, type ProjectStageSchema, type ReviewSeriesSchema, type SprintSchema, type TaskSchema } from '@lgtm/api/work';
import { controlledWatch } from './repository-server';

// Each connection starts with the current records. A saved change belongs only
// to streams that already received their snapshot.
function planningWatch<I extends DescMessage, O extends DescMessage, Row extends { id?: string }>(
  method: DescMethodServerStreaming<I, O>,
  all: (rows: Row[]) => MessageInitShape<O>,
  saved?: (row: Row) => MessageInitShape<O>,
) {
  const watch = controlledWatch<MessageInitShape<O>>();
  const calls: MessageShape<I>[] = [];
  let rows: Row[] | undefined;
  function send(frame: MessageInitShape<O>) {
    for (const attempt of watch.attempts) if (!attempt.aborted) attempt.send(frame);
  }
  // A write reply also changes what the next connection reads. It does not
  // send a watch frame, so tests can still check the reply independently.
  function remember(row: Row): Row {
    if (!rows) throw new Error('Send the initial planning snapshot before changing a record.');
    const index = rows.findIndex((old) => old.id === row.id);
    if (index === -1) rows.push(row);
    else rows[index] = row;
    return row;
  }
  return {
    calls, attempts: watch.attempts, remember,
    register(router: ConnectRouter) {
      router.rpc(method, (body, { signal }) => {
        calls.push(body);
        const frames = watch.read(signal);
        if (rows) watch.attempts.at(-1)!.send(all([...rows]));
        return frames;
      });
    },
    start(initial: Row[]) {
      rows = [...initial];
      send(all(initial));
    },
    save(row: Row) {
      if (!saved) throw new Error('This planning watch only serves snapshots.');
      send(saved(remember(row)));
    },
  };
}

export function planningWatches() {
  const stages = planningWatch(WorkService.method.watchProjectStages,
    (stages: MessageInitShape<typeof ProjectStageSchema>[]) => ({ change: { case: 'all' as const, value: { stages } } }),
    (value) => ({ change: { case: 'saved' as const, value } }));
  const sprints = planningWatch(WorkService.method.watchSprints,
    (sprints: MessageInitShape<typeof SprintSchema>[]) => ({ change: { case: 'all' as const, value: { sprints } } }));
  const tasks = planningWatch(WorkService.method.watchTasks,
    (tasks: MessageInitShape<typeof TaskSchema>[]) => ({ change: { case: 'all' as const, value: { tasks } } }));
  const reviews = planningWatch(WorkService.method.watchReviews,
    (series: MessageInitShape<typeof ReviewSeriesSchema>[]) => ({ change: { case: 'all' as const, value: { series } } }),
    (value) => ({ change: { case: 'saved' as const, value } }));
  return { stages, sprints, tasks, reviews };
}
