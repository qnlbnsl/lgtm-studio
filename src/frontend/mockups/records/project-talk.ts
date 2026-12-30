import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService, AgentRole, AgentState, ThreadItemKind, ToolKind, ToolStatus, MessageOrigin, MessageDelivery } from '@lgtm/api/agents';
import { RequestService, RequestState, RequestOutcome, RequestAnswerer, RequestAction, RequestDecision } from '@lgtm/api/requests';
import { ChatService, ChatScope, ChatState } from '@lgtm/api/chats';
import { WorkService, PostKind, PostStatus } from '@lgtm/api/work';
import { ProjectService, ProjectKind } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
const at = (minutes = 0) => timestampFromMs(Date.now() - minutes * 60000);
const wait = (signal: AbortSignal) => new Promise<void>(resolve => { if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true }); });
const unsupported = () => { throw new ConnectError('Outside the conversation sample.', Code.Unimplemented); };
const modes = new WeakMap<StudioServer, { screen: string; state: string }>();
export function add(server: StudioServer) {
  for (const id of ['q-open', 'q-large']) {
    const r = server.list<any>(RequestService.method.watchRequests).find(r => r.id === id);
    server.change(RequestService.method.watchRequests, id, { turn: 1n, threadItem: 5n, body: { case: 'question', value: { ...r.body.value, questions: r.body.value.questions.map((q: any) => ({ ...q,
      background: id === 'q-open' ? 'The project page and the conversation are both needed while reviewing the work.' : 'The thread sprint includes a queued task for loading large tool results.',
      impact: id === 'q-open' ? 'This choice sets how much of the project remains visible during a conversation.' : 'The threshold affects the initial payload of each long thread.',
      options: id === 'q-open' ? [{ label: 'Beside the page', description: 'Keep the project visible.' }, { label: 'In place of it', description: 'Give the thread the full width.' }] : [{ label: '64 KiB', description: 'Load larger results on request.' }, { label: '256 KiB', description: 'Keep more output available immediately.' }],
    })) } } });
  }
  server.save(ProjectService.method.watchProjects, { ...server.list<any>(ProjectService.method.watchProjects).find(p => p.id === 'console'), id: 'talk-main', kind: ProjectKind.REPOSITORY, name: 'Repository workspace', leadAgentId: 'talk-canonical', branch: 'master' });
  server.save(AgentService.method.watchAgents, { ...server.list<any>(AgentService.method.watchAgents).find(a => a.id === 'console-lead'), id: 'talk-canonical', projectId: 'talk-main', role: AgentRole.REPOSITORY_AGENT, name: 'Repository agent' });
  const agents = ['talk-project', 'talk-repository'].map((id, i) => ({ ...server.list<any>(AgentService.method.watchAgents).find(a => a.id === 'console-lead'), id, chatId: id, name: 'Chat agent', role: AgentRole.UNSPECIFIED, state: AgentState.IDLE, projectId: i ? 'talk-main' : 'console' }));
  server.set(AgentService.method.watchAgents, [...server.list<any>(AgentService.method.watchAgents), ...agents]);
  const chats: any[] = agents.map((a, i) => ({ id: a.id, agentId: a.id, title: i ? 'Repository notes' : 'Thread layout notes', scope: i ? ChatScope.REPOSITORY : ChatScope.PROJECT, projectId: i ? '' : 'console', repositoryId: i ? 'lgtm' : '', state: ChatState.OPEN, createdAt: at(30), updatedAt: at(25) }));
  const histories = new Map<string, any[]>();
  const subscribers = new Map<string, Set<(item: any) => void>>();
  const history = (id: string): any[] => {
    if (!histories.has(id)) {
      const item = (number: bigint, kind: ThreadItemKind, content: any) => ({ number, turn: 1n, threadRevision: number, beganAt: at(30 - Number(number)), kind, content });
      const req = server.list<any>(RequestService.method.watchRequests).find(r => r.agentId === id && ['q-open', 'q-large', 'talk-permission'].includes(r.id));
      const open = req?.state === RequestState.OPEN;
      const owner = (text: string) => ({ ...item(1n, ThreadItemKind.USER, { case: 'text', value: text }), origin: MessageOrigin.OWNER, delivery: MessageDelivery.BEGAN_TURN });
      const said = (number: bigint, text: string) => item(number, ThreadItemKind.AGENT, { case: 'text', value: text });
      let items: any[];
      if (id === 'console-lead') {
        const conclusion = open && req?.id === 'q-open' ? 'The layout question is in Questions.'
          : open && req?.id === 'talk-permission' ? 'I have requested permission to build the sample console.'
          : 'The navigation review is complete.';
        items = [
          owner('Review the navigation notes before the next thread task.'),
          said(2n, 'I will read the current guide and summarize the navigation.'),
          item(3n, ThreadItemKind.TOOLS, { case: 'tool', value: { title: 'Read docs/guide.md', kind: ToolKind.READ, status: ToolStatus.COMPLETED, preview: '# Guide\nChoose a project to begin.\nOpen its Files tab to explore the workspace.', outputBytes: 85n } }),
          { ...said(4n, 'The guide describes the Files tab. ' + conclusion), ...(req && { beganAt: req.askedAt }), references: [{ target: { case: 'file', value: { checkoutAgentId: 'console-lead', path: 'docs/guide.md' } } }] },
        ];
      } else if (id === 'threads-lead') {
        items = [owner('Summarize the thread sprint before the next task.'),
          said(2n, 'The latest-message task is in progress. Large tool results remain a queued task; the size threshold is a separate question.'),
          { ...said(3n, req ? 'The large-output question offers 64 KiB and 256 KiB thresholds.' : 'The sprint notes keep the large-output threshold separate from the current work.'), ...(req && { beganAt: req.askedAt }) }];
      } else if (id === 'talk-project') {
        items = [owner('Collect notes about the thread layout in this separate chat.'),
          said(2n, 'Thread layout notes can compare the readable width, tool disclosures and placement of the composer.'),
          said(3n, 'These notes are separate from the project lead conversation and do not change the sprint work.')];
      } else if (id === 'talk-repository') {
        items = [owner('Keep a short set of repository notes for the next review.'),
          said(2n, 'The repository guide describes how to choose a project and open its Files tab.'),
          said(3n, 'Repository notes apply across projects. Project-specific layout decisions stay with their leads.')];
      } else if (id === 'talk-canonical') {
        items = [owner('Summarize the repository before I choose a project.'),
          said(2n, 'The repository contains the sample application, its guide and navigation decisions.'),
          said(3n, 'Use Files to read the repository and Chats to start a separate repository conversation.')];
      } else {
        // Preserve the current shared thread records, including another area's override.
        items = [...server.list<any>(AgentService.method.watchThread)];
      }
      if (req && ['console-lead', 'threads-lead'].includes(id)) items.push({ ...item(5n, ThreadItemKind.REQUEST, undefined), requestId: req.id, beganAt: req.askedAt });
      histories.set(id, items);
    }
    return histories.get(id)!;
  };
  server.use(router => {
    router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
      const mode = modes.get(server);
      if (agentId === 'console-lead' && mode?.screen === 'lead' && mode.state === 'loading') { await wait(signal); return; }
      const empty = agentId === 'console-lead' && mode?.screen === 'lead' && mode.state === 'empty';
      let initial = true, wake = () => {};
      const queue: any[] = [];
      const notify = (item: any) => { queue.push(item); wake(); };
      const listeners = subscribers.get(agentId) ?? new Set(); subscribers.set(agentId, listeners); listeners.add(notify);
      signal.addEventListener('abort', () => wake(), { once: true });
      try { while (!signal.aborted) {
        if (initial) { initial = false; const items = empty ? [] : history(agentId); yield { change: { case: 'all', value: { threadRevision: items.at(-1)?.threadRevision ?? 1n, items } } }; }
        else if (queue.length) yield { change: { case: 'saved', value: queue.shift() } };
        else await new Promise<void>(resolve => { wake = resolve; });
      } } finally { listeners.delete(notify); }
    });
    return [AgentService.method.watchThread];
  });
  server.answer(RequestService.method.answerRequest, ({ requestId, answer }) => {
    if (!['q-open', 'q-large', 'talk-permission'].includes(requestId)) return unsupported();
    const request = server.list<any>(RequestService.method.watchRequests).find(r => r.id === requestId);
    if (!request || request.state !== RequestState.OPEN) throw new ConnectError('The question is no longer open.', Code.FailedPrecondition);
    const saved = { ...request, state: RequestState.CLOSED, closedAt: at(), outcome: answer.case === 'decision' ? (answer.value === RequestDecision.ALLOW ? RequestOutcome.ALLOWED : RequestOutcome.DENIED) : RequestOutcome.ANSWERED, answer: { by: RequestAnswerer.OWNER, answer } };
    server.save(RequestService.method.watchRequests, saved);
    return { request: saved };
  });
  server.answer(AgentService.method.sendMessage, ({ agentId, text }) => {
    if (!['console-lead', 'threads-lead', 'talk-canonical', ...chats.map(a => a.agentId)].includes(agentId)) return unsupported();
    const items = history(agentId), number = items.at(-1).number + 1n;
    items.push({ number, turn: number, threadRevision: number, beganAt: at(), kind: ThreadItemKind.USER, origin: MessageOrigin.OWNER, delivery: MessageDelivery.BEGAN_TURN, content: { case: 'text', value: text } });
    items.push({ number: number + 1n, turn: number, threadRevision: number + 1n, beganAt: at(), kind: ThreadItemKind.AGENT, content: { case: 'text', value: 'I have recorded your note for the next review.' } });
    subscribers.get(agentId)?.forEach(notify => { notify(items.at(-2)); notify(items.at(-1)); });
    return { turn: number };
  });
  server.answer(AgentService.method.getToolOutput, ({ agentId }) => { if (!['console-lead', 'threads-lead', 'talk-canonical', ...chats.map(a => a.agentId)].includes(agentId)) return unsupported(); return { text: '# Guide\nChoose a project to begin.\nOpen its Files tab to explore the workspace.' }; });
  server.answer(ChatService.method.listChats, async ({ projectId, repositoryId }, { signal }) => {
    if (projectId !== 'console' && repositoryId !== 'lgtm') return unsupported();
    const mode = modes.get(server);
    if (mode?.screen === 'chats' && mode.state === 'loading') { await wait(signal); return {}; }
    if (mode?.screen === 'chats' && mode.state === 'error') throw new ConnectError('The sample chat list could not be read.', Code.Unavailable);
    return { chats: mode?.screen === 'chats' && mode.state === 'empty' ? [] : chats.filter(c => c.projectId === projectId && c.repositoryId === repositoryId) };
  });
  server.answer(ChatService.method.getReadUp, ({ repositoryId }) => { if (repositoryId !== 'lgtm') return unsupported(); return { text: 'Keep the navigation guide beside the source.' }; });
  server.answer(ChatService.method.createChat, ({ projectId, repositoryId, scope, text }) => {
    if (projectId !== 'console' && repositoryId !== 'lgtm') return unsupported();
    const id = 'talk-created-' + chats.length;
    server.save(AgentService.method.watchAgents, { ...agents[0], id, chatId: id, projectId: projectId || '' });
    const chat = { id, agentId: id, scope, projectId, repositoryId, title: text.slice(0, 50), state: ChatState.OPEN, createdAt: at() }; chats.push(chat); histories.set(id, [{ number: 1n, turn: 1n, threadRevision: 1n, beganAt: at(), kind: ThreadItemKind.USER, origin: MessageOrigin.OWNER, delivery: MessageDelivery.BEGAN_TURN, content: { case: 'text', value: text } }]); return { chat };
  });
  server.answer(WorkService.method.markChannelRead, ({ channelId }) => { if (!channelId.startsWith('ch-console-')) return unsupported(); server.change(WorkService.method.watchChannels, channelId, { ownerUnread: 0 }); return {}; });
  server.answer(WorkService.method.createPost, request => {
    if (request.projectId !== 'console' || !request.channelId?.startsWith('ch-console-')) return unsupported();
    const sequence = server.list<any>(WorkService.method.watchPosts).filter(p => p.channelId === request.channelId).reduce((n, p) => p.sequence > n ? p.sequence : n, 0n) + 1n;
    const post = { ...request, id: 'talk-owner-' + sequence, sequence, fromOwner: true, sentAt: at(), status: request.needsReply ? PostStatus.OPEN : PostStatus.NO_REPLY_NEEDED };
    server.save(WorkService.method.watchPosts, post); return { post };
  });
  server.answer(WorkService.method.setPostAnswered, ({ postId, answered }) => {
    if (!['talk-post', 'talk-reply'].includes(postId)) return unsupported();
    server.change(WorkService.method.watchPosts, postId, { status: answered ? PostStatus.CLOSED_BY_OWNER : PostStatus.OPEN, answeredAt: answered ? at() : undefined });
    return { post: server.list<any>(WorkService.method.watchPosts).find(p => p.id === postId) };
  });
  // Replace the stale handoff claim with progress that agrees with task 18 still being held.
  server.change(WorkService.method.watchPosts, 'p2', { kind: PostKind.NOTE, text: 'I am keeping the latest message visible while the thread task continues.' });
  server.change(WorkService.method.watchPosts, 'p3', { text: 'The thread sprint is in progress. The large-output threshold still needs a decision.' });
  server.save(WorkService.method.watchPosts, { id: 'talk-post', projectId: 'console', channelId: 'ch-console-leads', sequence: 4n, authorAgentId: 'threads-lead', kind: PostKind.QUESTION, text: 'Should the navigation guide include a short example?', toOwner: true, needsReply: true, status: PostStatus.OPEN, sentAt: at(5) });
  server.save(WorkService.method.watchPosts, { id: 'talk-reply', projectId: 'console', channelId: 'ch-console-leads', sequence: 5n, fromOwner: true, kind: PostKind.NOTE, text: 'Keep the example short enough to read beside the source.', replyToPostId: 'talk-post', status: PostStatus.NO_REPLY_NEEDED, sentAt: at(4) });
}
export function talkState(server: StudioServer, screen: string, state: string) {
  modes.set(server, { screen, state });
  if (screen === 'questions' && state === 'empty') server.set(RequestService.method.watchRequests, server.list<any>(RequestService.method.watchRequests).filter(r => r.projectId !== 'console'));
  if (screen === 'questions' && ['answered', 'cancelled'].includes(state)) server.change(RequestService.method.watchRequests, 'q-open', { state: RequestState.CLOSED, closedAt: at(2), outcome: state === 'answered' ? RequestOutcome.ANSWERED : RequestOutcome.WITHDRAWN, ...(state === 'answered' && { answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ options: [0] }] } } } }) });
  if (state === 'permission-request') {
    server.remove(RequestService.method.watchRequests, 'q-open');
    server.save(RequestService.method.watchRequests, { id: 'talk-permission', projectId: 'console', agentId: 'console-lead', runnerId: 'studio', state: RequestState.OPEN, turn: 1n, threadItem: 5n, askedAt: at(3), body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Build the sample console', subject: { case: 'command', value: 'npm run build' }, folder: 'sample-console' } } });
  }
  if (screen === 'lead' && ['empty', 'conversation'].includes(state)) server.set(RequestService.method.watchRequests, server.list<any>(RequestService.method.watchRequests).filter(r => r.agentId !== 'console-lead'));
  if (state === 'machine-offline') server.change(RunnerService.method.watchRunners, 'studio', { state: RunnerState.OFFLINE, lastSeen: at(12) });
  if (screen === 'board' && state === 'no-posts') server.set(WorkService.method.watchPosts, server.list<any>(WorkService.method.watchPosts).filter(p => p.channelId !== 'ch-console-leads'));
  if (screen === 'board' && state === 'loading') server.use(router => { router.rpc(WorkService.method.watchPosts, async function* (_, { signal }) { await wait(signal); }); return [WorkService.method.watchPosts]; });
}
