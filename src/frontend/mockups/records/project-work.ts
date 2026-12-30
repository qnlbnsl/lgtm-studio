import type { StudioServer } from '../host/runtime';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { WorkService, TaskEventKind, TaskOutcome, TaskState } from '@lgtm/api/work';
import { AgentService } from '@lgtm/api/agents';
import { GitService } from '@lgtm/api/checkouts';
import { RequestService } from '@lgtm/api/requests';

const at = (minutes: number) => timestampFromMs(Date.now() - minutes * 60000);
export function add(server: StudioServer) {
  for (const sprint of server.list<any>(WorkService.method.watchSprints).filter(sprint => sprint.projectId === 'console')) {
    server.change(WorkService.method.watchSprints, sprint.id, {
      taskCounts: server.list<any>(WorkService.method.watchTasks).filter(t => t.sprintId === sprint.id).reduce((counts, task) => { const key = ({ [TaskState.QUEUED]: 'queued', [TaskState.CLAIMED]: 'claimed', [TaskState.REVIEW]: 'review', [TaskState.DONE]: 'done' })[task.state]; if (key) counts[key] = (counts[key] || 0) + 1; return counts; }, {} as Record<string, number>),
      plan: sprint.id === 'sp1' ? '# Navigation foundation\n\n## Repository tree\nKeep each folder disclosure independent.' : sprint.id === 'sp7' ? '# Phone layout\n\n## Phone gutter\nKeep one pane visible at a time.' : '# Readable threads\nKeep the conversation readable while work continues.\n\n## Latest message\nOpen at the latest message and preserve the draft.\n\n## Tool disclosures\nGroup tool calls under a single disclosure.',
      acceptance: [{ id: sprint.id + '-navigation', label: sprint.id === 'sp1' ? 'Independent folder disclosures' : sprint.id === 'sp7' ? 'Tabs fit the phone' : 'Open the latest message', state: sprint.id === 'sp1' ? 'verified' : 'pending', expectedResult: sprint.goal, ...(sprint.id === 'sp1' && { evidence: 'The local navigation observation passed.' }) }],
    });
  }
  for (const task of server.list<any>(WorkService.method.watchTasks).filter(task => task.projectId === 'console')) {
    const finished = task.state === TaskState.DONE || task.state === TaskState.REVIEW;
    const commit = (task.id === 't11' ? 'c' : 'b').repeat(40);
    const filesChanged = task.id === 't11' ? ['src/app.ts', 'src/theme.ts', 'src/state.ts', 'src/routes.ts'] : ['src/state.ts', 'package.json'];
    server.change(WorkService.method.watchTasks, task.id, {
      planSection: task.sprintId === 'sp1' ? 'Repository tree' : task.sprintId === 'sp7' ? 'Phone gutter' : task.id === 't21' ? 'Tool disclosures' : 'Latest message',
      history: [{ kind: TaskEventKind.ADDED, at: at(120), byOwner: true },
        ...(task.holderAgentId ? [{ kind: TaskEventKind.CLAIMED, at: at(60), agentId: task.holderAgentId, harness: server.list<any>(AgentService.method.watchAgents).find(a => a.id === task.holderAgentId)?.harness || 'claude', modelId: 'sonnet', effortId: 'high' }] : []),
        ...(finished ? [{ kind: TaskEventKind.FINISHED, at: at(task.id === 't11' ? 85 : 20), agentId: task.id === 't11' ? 'threads-lead' : task.holderAgentId, byOwner: task.id !== 't11' && !task.holderAgentId, outcome: TaskOutcome.COMPLETE, commit, note: 'The local observation passed.' }] : [])],
      ...(finished && { outcome: TaskOutcome.COMPLETE, summary: task.state === TaskState.DONE ? 'The assigned behaviour is complete. The local navigation observation passed.' : 'The assigned behaviour is ready for independent review.', commit, filesChanged }),
      acceptance: [{ id: task.id + '-behaviour', label: 'The assigned behaviour works', state: task.state === TaskState.DONE ? 'verified' : 'pending', expectedResult: task.doneWhen, ...(task.state === TaskState.DONE && { evidence: 'The local navigation observation passed.' }) }],
    });
  }
  // Scope the waiting question to the sprint it concerns; other requests stay intact.
  server.change(RequestService.method.watchRequests, 'q-large', { sprintId: 'sp2' });
  server.change(AgentService.method.watchAgents, 'threads-b1', { context: { usedTokens: 42000n, windowTokens: 200000n, observedAt: at(0) }, assignmentTaskId: 't18', activity: 'Keeping the latest message visible' });
}

// A page-local branch override keeps the shared Git fixtures untouched. These five
// entries match their existing getGitDiff patches and readFile contents exactly.
export function workerCheckout(server: StudioServer) {
  server.answer(GitService.method.getGitStatus, () => ({ status: {
    branch: 'feature/thread-view', head: 'a'.repeat(40), ahead: 2, behind: 0,
    changes: [
      { path: 'README.md', index: 'M', worktree: ' ', added: 1, deleted: 1 },
      { path: 'src/app.ts', index: ' ', worktree: 'M', added: 1, deleted: 1 },
      { path: 'src/theme.ts', index: 'M', worktree: ' ', added: 1, deleted: 1 },
      { path: 'docs/guide.md', index: ' ', worktree: 'M', added: 1, deleted: 0 },
      { path: 'src/thread.ts', index: '?', worktree: '?', added: 3, deleted: 0 },
    ],
  } }));
}
