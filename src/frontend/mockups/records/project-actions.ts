import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionService, ActionFileSchema, ActionJobSchema, RunState, ActionRole } from '@lgtm/api/actions';
import { sampleActionFiles } from '../../../client/ui/e2e/support/studio/workflow-sample';
export const actionWorkflowTexts: Record<string, string> = {
  '.github/workflows/check.yml': `name: Check
on: workflow_dispatch
jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - run: echo "Check navigation"
`,
  '.github/workflows/publish.yml': `name: Publish
on:
  workflow_dispatch:
    inputs:
      version:
        type: string
        required: true
        description: The version to publish.
      channel:
        type: choice
        description: The release channel.
        options: [preview, stable]
        default: preview
      dry_run:
        type: boolean
        default: true
      replicas:
        type: number
        default: 0
      target:
        type: environment
jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - run: echo "Prepare sample release"
`,
};
const at = (minutes: number) => timestampFromMs(Date.now() - minutes * 60000);
const own = (r: { projectId?: string; repositoryId?: string }) => {
  if (!((r.projectId === 'console' && !r.repositoryId) || (r.repositoryId === 'lgtm' && !r.projectId))) throw new ConnectError('Another area owns this record.', Code.Unimplemented);
};
export function add(server: StudioServer) {
  const files = sampleActionFiles.filter(f => !f.manualUnavailable).map(f => create(ActionFileSchema, { ...f, approved: true, workflowSha256: 'd'.repeat(64), jobs: [create(ActionJobSchema, { id: 'verify', name: 'Verify console' })] }));
  const runs = [false, true].map(failed => ({ id: failed ? 'console-failed' : 'console-passed', projectId: 'console', repositoryId: undefined, path: files[0].path, name: 'Check console', branch: 'feature/console', commit: (failed ? 'b' : 'a').repeat(40), role: ActionRole.CHECK, state: failed ? RunState.FAILED : RunState.PASSED, tests: { passed: failed ? 7 : 8, failed: failed ? 1 : 0, skipped: 0, failures: failed ? [{ name: 'Project navigation', file: 'src/routes.ts', message: 'Expected the Messages tab in the project navigation.' }] : [] }, createdAt: at(failed ? 30 : 8), startedAt: at(failed ? 30 : 8), endedAt: at(failed ? 28 : 6), jobs: [{ id: 'verify', name: 'Verify console', state: failed ? RunState.FAILED : RunState.PASSED, steps: [{ name: 'Read workspace', state: RunState.PASSED }, { name: 'Check navigation', state: failed ? RunState.FAILED : RunState.PASSED }] }] }));
  for (const run of runs) server.save(ActionService.method.watchActionRuns, run);
  server.answer(ActionService.method.listActions, req => {
    own(req);
    return { actions: files, reviewContent: req.reviewPath ? new TextEncoder().encode(actionWorkflowTexts[req.reviewPath]) : undefined };
  });
  server.answer(ActionService.method.setActionApproval, req => { own(req); const file = files.find(f => f.path === req.path); if (!file) throw new ConnectError('Unknown sample action.', Code.Unimplemented); file.approved = req.approved; return {}; });
  server.answer(ActionService.method.runAction, req => { own(req); const run = { ...runs[0], id: req.repositoryId ? 'repository-manual' : 'console-manual', projectId: req.projectId || undefined, repositoryId: req.repositoryId || undefined, branch: req.repositoryId ? 'master' : 'feature/console', commit: (req.repositoryId ? 'c' : 'a').repeat(40), path: req.path, name: files.find(f => f.path === req.path)?.name, state: RunState.QUEUED, createdAt: at(0), startedAt: undefined, endedAt: undefined, jobs: [], tests: undefined }; server.save(ActionService.method.watchActionRuns, run); return { run }; });
  server.answer(ActionService.method.cancelActionRun, ({ runId }) => { const run = server.list<any>(ActionService.method.watchActionRuns).find(r => r.id === runId && (r.projectId === 'console' || r.repositoryId === 'lgtm')); if (!run) throw new ConnectError('Another area owns this run.', Code.Unimplemented); server.change(ActionService.method.watchActionRuns, runId, { state: RunState.CANCELLED, endedAt: at(0), jobs: run.jobs.map((j: any) => ({ ...j, state: RunState.CANCELLED })) }); return {}; });
  server.answer(ActionService.method.readActionLog, ({ runId, step, offset }) => { if (!server.list<any>(ActionService.method.watchActionRuns).some(r => r.id === runId && (r.projectId === 'console' || r.repositoryId === 'lgtm'))) throw new ConnectError('Another area owns this log.', Code.Unimplemented); const data = new TextEncoder().encode(runId === 'console-failed' && step === 1 ? 'FAIL navigation\nError: expected the Messages tab in the project navigation.\n' : step === 0 ? 'Read console workspace.\n' : 'Navigation checks passed.\n'); return { data: data.slice(Number(offset)), size: BigInt(data.length) }; });
}
export function actionState(server: StudioServer, state: string) {
  if (state === 'empty') { server.set(ActionService.method.watchActionRuns, server.list<any>(ActionService.method.watchActionRuns).filter(r => r.projectId !== 'console')); server.answer(ActionService.method.listActions, req => { own(req); return { actions: [] }; }); }
  if (state === 'error') server.answer(ActionService.method.listActions, req => { own(req); throw new ConnectError('The console action files could not be read.', Code.Unavailable); });
  if (state === 'approval') {
    const file = create(ActionFileSchema, { ...sampleActionFiles[0], approved: false, workflowSha256: 'd'.repeat(64), jobs: [create(ActionJobSchema, { id: 'verify', name: 'Verify console' })] });
    server.answer(ActionService.method.listActions, req => { own(req); return { actions: [file], reviewContent: new TextEncoder().encode(actionWorkflowTexts[file.path]) }; });
    server.answer(ActionService.method.setActionApproval, req => { own(req); file.approved = req.approved; return {}; });
  }
}
