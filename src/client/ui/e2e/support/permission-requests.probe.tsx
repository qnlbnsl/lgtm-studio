// A page that shows the Questions view of a project from a server (stage 1, part 2, item s1-perm-W1).
//
// It connects through the website's own discovery and watches, and draws the Questions view by the
// address after the #. It also lets the test call the website's actions of requests and levels.
import '../../src/css/tokens.css';
import '../../src/css/base.css';
import '../../src/css/screens.css';
import { render } from 'preact';
import { create } from '@bufbuild/protobuf';
import { ThreadItemKind, ThreadItemSchema } from '@lgtm/api/agents';
import * as act from '../../src/actions';
import { byId, emptyState } from '../../src/data';
import { store, useRoute, useStore } from '../../src/lib';
import { QuestionsTab } from '../../src/screens/questions';
import { setPermissionSettingsOnServer } from '../../src/server/agent-actions';
import { requestThreadItem } from '../../src/server/agent-thread';
import { permissionLevel, requestRecordsReady } from '../../src/server/requests';
import { captureSession, start } from '../../src/server/sync';
import type { QuestionReply } from '../../src/server/requests';
import { Toasts } from '../../src/ui';
import type { State } from '../../src/types';

// The website's shell seeds the page's own view state. This page starts it empty.
store.state = { ...emptyState(), ui: {}, workflow: {}, notifications: [] } as unknown as State;

function Shell() {
  const s = useStore();
  const route = useRoute();
  const [top, id, view] = route.parts;
  const project = top === 'p' ? byId(s.projects, id) : undefined;
  return <div class="app" style="height:100vh;display:flex;flex-direction:column">
    <main class="view-body" style="flex:1;min-height:0;display:flex;flex-direction:column">
      {project && view === 'questions' && <QuestionsTab s={s} project={project} route={route} />}
    </main>
    <Toasts s={s} />
  </div>;
}

const probe = {
  ready() {
    const scope = captureSession();
    return !!scope && requestRecordsReady(scope);
  },
  requests() {
    return store.state.requests.map(({ id, kind, status, title, command, folder, files, tool, options, answer, answerKind, outcome, multi, ownText }) =>
      ({ id, kind, status, title, command, folder, files, tool, options: options?.map((o) => o.id), answer, answerKind, outcome, multi, ownText }));
  },
  settings() {
    const { standingRules, defaultPermission, defaultWorkerPermission } = store.state.settings;
    return { standingRules, defaultPermission, defaultWorkerPermission };
  },
  answer(requestId: string, optionId: string | null, text?: string) {
    return act.answerRequest(requestId, optionId, text) !== undefined;
  },
  answerQuestions(requestId: string, replies: QuestionReply[]) {
    return act.answerQuestions(requestId, replies) !== undefined;
  },
  setLevel(agentId: string, mode: string) {
    return act.setAgentConfig(agentId, { permission: mode }) !== undefined;
  },
  setSettings(lead: string, worker: string, rulesAnswer: boolean) {
    const scope = captureSession();
    if (!scope) return false;
    void setPermissionSettingsOnServer(scope, { leadLevel: permissionLevel(lead), workerLevel: permissionLevel(worker), rulesAnswer });
    return true;
  },
  threadItem(number: number, requestId: string, kind = ThreadItemKind.REQUEST) {
    return requestThreadItem(create(ThreadItemSchema, { number: BigInt(number), kind, requestId })) ?? null;
  },
};
declare global {
  interface Window { permissionProbe: typeof probe }
}
window.permissionProbe = probe;

render(<Shell />, document.body);
start(() => {});
