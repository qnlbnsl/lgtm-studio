// The requests that agents wait on, from the server's RequestService (stage 1, part 2).
//
// The server sends every open request and the newest 500 closed ones, then each change. This file
// keeps them, and writes them into `s.requests` in the shape that the screens of questions and
// approvals already read. It also keeps the owner's permission settings, and writes them into the
// fields of `s.settings` that the Settings screen reads.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { PermissionLevel } from '@lgtm/api/agents';
import {
  RequestAction, RequestAnswerer, RequestDecision, RequestOutcome, RequestService, RequestState,
  type AnswerRequestRequestSchema, type QuestionAnswer, type PermissionSettings, type Request as RequestRecord, type RequestTool,
} from '@lgtm/api/requests';
import { PERMISSION_MODES } from '../data';
import { store } from '../lib';
import { t } from '../texts';
import type { Request as DisplayRequest, RequestOption, State } from '../types';
import { agentActionFailure } from './agent-copy';
import type { WatchDelivery } from './agent-records';
import { offers } from './api';
import { followWatch, type SessionScope, type WatchFeed } from './sync';

/** True when the connected server names the request service in its discovery reply. */
export const requestsOffered = (): boolean => offers(RequestService.typeName);

interface RequestRecords {
  scope: SessionScope;
  state: State;
  requestFeed: WatchFeed;
  settingsFeed: WatchFeed;
  requests: Map<string, RequestRecord>;
  submissions: Map<string, QuestionSubmission>;
  settings: PermissionSettings | undefined;
}

let binding: RequestRecords | undefined;

function currentRecords(scope = binding?.scope): RequestRecords | undefined {
  if (binding && scope === binding.scope && scope.isCurrent() && !scope.signal.aborted && binding.state === store.state) {
    return binding;
  }
}

// ---- levels ---------------------------------------------------------------------------

/** The name of a level, as the screens and `Agent.permission` name it. Unspecified has no name. */
export function permissionMode(level: PermissionLevel): string {
  return PERMISSION_MODES[level - 1] ?? '';
}

/** The level of a name that the screens use. A name that is no level is unspecified. */
export function permissionLevel(mode: string): PermissionLevel {
  const index = PERMISSION_MODES.indexOf(mode);
  return index === -1 ? PermissionLevel.UNSPECIFIED : (index + 1) as PermissionLevel;
}

// ---- the records that the screens read ---------------------------------------------------

/**
 * How a closed request ended, in one word for the screens. The screens of part 2 write its sentence;
 * until then a closed card shows the label of `answerKind`, or "Cancelled".
 */
export type RequestOutcomeWord =
  | 'allowed' | 'denied' | 'allowed-by-rule' | 'denied-by-rule' | 'refused-by-level' | 'chosen' | 'answered'
  | 'withdrawn' | 'turn-ended' | 'agent-ended' | 'runner-restarted' | 'not-delivered' | 'no-active-turn';

const outcomeWords: Record<RequestOutcome, RequestOutcomeWord | undefined> = {
  [RequestOutcome.UNSPECIFIED]: undefined,
  [RequestOutcome.ALLOWED]: 'allowed',
  [RequestOutcome.DENIED]: 'denied',
  [RequestOutcome.ALLOWED_BY_RULE]: 'allowed-by-rule',
  [RequestOutcome.DENIED_BY_RULE]: 'denied-by-rule',
  [RequestOutcome.REFUSED_BY_LEVEL]: 'refused-by-level',
  [RequestOutcome.CHOSEN]: 'chosen',
  [RequestOutcome.ANSWERED]: 'answered',
  [RequestOutcome.WITHDRAWN]: 'withdrawn',
  [RequestOutcome.TURN_ENDED]: 'turn-ended',
  [RequestOutcome.AGENT_ENDED]: 'agent-ended',
  [RequestOutcome.RUNNER_RESTARTED]: 'runner-restarted',
  [RequestOutcome.NOT_DELIVERED]: 'not-delivered',
  [RequestOutcome.NO_ACTIVE_TURN]: 'no-active-turn',
};

// The outcomes in which someone answered the request. Every other outcome closed it without an answer.
const answeredOutcomes = new Set([
  RequestOutcome.ALLOWED, RequestOutcome.DENIED, RequestOutcome.ALLOWED_BY_RULE, RequestOutcome.DENIED_BY_RULE,
  RequestOutcome.REFUSED_BY_LEVEL, RequestOutcome.CHOSEN, RequestOutcome.ANSWERED,
]);

// The label of a decision, by the kinds that the existing cards already name.
const answerKinds: Partial<Record<RequestOutcome, string>> = {
  [RequestOutcome.ALLOWED]: 'allow_once',
  [RequestOutcome.DENIED]: 'reject_once',
  [RequestOutcome.ALLOWED_BY_RULE]: 'allow_always',
  [RequestOutcome.DENIED_BY_RULE]: 'reject_always',
  // A refusal by the level has no sentence of its own yet. It reads as denied until part 2's screens name it.
  [RequestOutcome.REFUSED_BY_LEVEL]: 'reject_once',
};

const kindLabels: Record<string, string> = {
  allow_once: t('ui.request_outcome.by_kind.allow_once'),
  allow_always: t('ui.request_outcome.by_kind.allow_always'),
  reject_once: t('ui.request_outcome.by_kind.reject_once'),
  reject_always: t('ui.request_outcome.by_kind.reject_always'),
};

const actionWords: Record<RequestAction, string> = {
  [RequestAction.UNSPECIFIED]: '',
  [RequestAction.READ]: 'read',
  [RequestAction.EDIT]: 'edit',
  [RequestAction.EXECUTE]: 'execute',
  [RequestAction.FETCH]: 'fetch',
  [RequestAction.TOOL]: 'tool',
  [RequestAction.MODE]: 'mode',
  [RequestAction.SANDBOX]: 'sandbox',
  [RequestAction.PERSONAL_FILE]: 'personal_file',
};

/** Fields that only a request from the server has. */
export interface ServerRequestFields {
  /** The record as the server sent it, for the screens that need more than the shared fields. */
  record: RequestRecord;
  /** How a closed request ended. Absent while it is open. */
  outcome?: RequestOutcomeWord;
  /** The action of a permission request: read, edit, execute, fetch, tool, mode or sandbox. */
  action?: string;
  host?: string;
  /** The tool server of a tool request. Empty for a tool of the harness itself. */
  toolServer?: string;
  preview?: string;
  /** True when a text or a list of the request was shortened. */
  cut?: boolean;
  /** True when a path of the request could not be resolved and was left out. */
  unresolved?: boolean;
  /** True when the owner may write an answer of their own to the one question. */
  ownText?: boolean;
  multi?: boolean;
}
export type ServerRequest = DisplayRequest & ServerRequestFields;

const toolName = (tool: RequestTool) => tool.name;

/** The labels of the options of a form's questions, chosen by the answer's indexes, and the owner's own text. */
function questionAnswerText(record: RequestRecord): string {
  const { answer, body } = record;
  if (answer?.answer.case !== 'answers' || body.case !== 'question') return '';
  return answer.answer.value.answers.flatMap((one, index) => {
    const options = body.value.questions[index]?.options ?? [];
    return [...one.options.map((i) => options[i]?.label ?? ''), one.text ?? ''].filter(Boolean);
  }).join(', ');
}

/** The words that a closed card shows as its answer. */
function answerText(record: RequestRecord): string {
  const { answer, body } = record;
  if (!answer || !answeredOutcomes.has(record.outcome)) return '';
  if (answer.answer.case === 'answers') return questionAnswerText(record);
  if (answer.answer.case === 'choice' && body.case === 'permission') {
    const id = answer.answer.value;
    return body.value.choices.find((choice) => choice.id === id)?.label ?? '';
  }
  const kind = answerKinds[record.outcome];
  return kind ? kindLabels[kind] ?? '' : '';
}

function permissionOptions(record: RequestRecord): RequestOption[] {
  const { body } = record;
  if (body.case !== 'permission') return [];
  if (body.value.action === RequestAction.MODE) {
    return body.value.choices.map((choice, index) => ({
      id: 'choice:' + choice.id, label: choice.label, kind: choice.allows ? 'allow' : 'deny',
      ...(choice.allows && index === body.value.choices.findIndex((c) => c.allows) && { primary: true }),
    }));
  }
  const options: RequestOption[] = [{ id: 'allow', label: t('ui.brief_card.allow'), primary: true }];
  if (record.ruleOptions.length) options.push({ id: 'always', label: t('mission.always.allow') });
  options.push({ id: 'deny', label: t('ui.brief_card.deny') });
  if (record.ruleOptions.length) options.push({ id: 'never', label: t('mission.always.deny') });
  return options;
}

/** One request from the server, in the shape of the records that the screens read. */
export function displayRequest(record: RequestRecord): ServerRequest {
  const open = record.state === RequestState.OPEN;
  const closedAt = record.closedAt ? timestampMs(record.closedAt) : undefined;
  const display: ServerRequest = {
    id: record.id, agent: record.agentId, project: record.projectId, record,
    kind: record.body.case === 'question' ? 'question' : 'approval',
    title: '', createdAt: record.askedAt ? timestampMs(record.askedAt) : 0,
    status: open ? 'open' : answeredOutcomes.has(record.outcome) ? 'answered' : 'cancelled',
    ...(record.taskId && { task: record.taskId }),
    ...(record.sprintId && { sprint: record.sprintId }),
    ...(record.statement !== undefined && { statement: record.statement }),
  };
  if (!open) {
    const outcome = outcomeWords[record.outcome];
    if (outcome) display.outcome = outcome;
    display.answer = answerText(record);
    const kind = answerKinds[record.outcome];
    if (kind) display.answerKind = kind;
    if (closedAt !== undefined) display.answeredAt = closedAt;
  }
  const { body } = record;
  if (body.case === 'question' && body.value.importChoice) display.importChoice = body.value.importChoice;
  if (body.case === 'permission') {
    const asked = body.value;
    display.title = asked.title;
    display.action = actionWords[asked.action];
    display.folder = asked.folder ?? '';
    display.command = asked.subject.case === 'command' ? asked.subject.value : null;
    if (asked.subject.case === 'files') {
      display.files = [...asked.subject.value.paths];
      if (asked.subject.value.unresolved) display.unresolved = true;
    }
    if (asked.subject.case === 'host') display.host = asked.subject.value;
    if (asked.subject.case === 'tool') {
      display.tool = toolName(asked.subject.value);
      display.toolServer = asked.subject.value.server;
    }
    if (asked.preview) display.preview = asked.preview;
    if (asked.cut) display.cut = true;
    if (open) display.options = permissionOptions(record);
  } else if (body.case === 'question') {
    const { message, questions } = body.value;
    const [first] = questions;
    display.title = (questions.length === 1 ? first?.header || first?.text : message) || first?.text || message;
    const text = questions.length === 1 ? first?.text : message;
    if (text) display.body = text;
    // A form of one question is answered from the existing screens. A form of several needs the part 2 form.
    if (first && questions.length === 1) {
      display.options = first.options.map((option, index) => ({
        id: 'option:' + index, label: option.label, ...(option.description && { note: option.description }),
      }));
      if (first.multiple) display.multi = true;
      if (first.ownText) display.ownText = true;
    }
  }
  return display;
}

function projectRequests(s: State, records: RequestRecords): void {
  s.requests = [...records.requests.values()]
    .sort((a, b) => (a.askedAt && b.askedAt ? timestampMs(a.askedAt) - timestampMs(b.askedAt) : 0))
    .map(displayRequest);
}

function projectSettings(s: State, settings: PermissionSettings): void {
  s.settings.standingRules = settings.rulesAnswer;
  const lead = permissionMode(settings.leadLevel);
  const worker = permissionMode(settings.workerLevel);
  if (lead) s.settings.defaultPermission = lead;
  // The Settings screen of part 2 reads this field for the default level of a worker.
  if (worker) s.settings.defaultWorkerPermission = worker;
}

// ---- the watches ----------------------------------------------------------------------

/** Follows the requests and the permission settings until the returned function is called. */
export function startRequestRecords(scope: SessionScope, deliver?: WatchDelivery): () => void {
  const records: RequestRecords = {
    scope, state: store.state,
    requestFeed: { controller: new AbortController() },
    settingsFeed: { controller: new AbortController() },
    requests: new Map(), submissions: new Map(), settings: undefined,
  };
  binding = records;
  const requests = () => scope.clients.requests;
  void followWatch(scope, records.requestFeed, (signal) => requests().watchRequests({}, { signal }), (s, { change }) => {
    if (change.case === 'all') {
      records.requests.clear();
      for (const request of change.value.requests) records.requests.set(request.id, request);
    } else if (change.case === 'saved') {
      records.requests.set(change.value.id, change.value);
    } else if (change.case === 'removedId') {
      records.requests.delete(change.value);
    } else {
      return;
    }
    for (const id of records.submissions.keys()) {
      if (records.requests.get(id)?.state !== RequestState.OPEN) records.submissions.delete(id);
    }
    projectRequests(s, records);
  }, deliver);
  void followWatch(scope, records.settingsFeed, (signal) => requests().watchPermissionSettings({}, { signal }), (s, { change }) => {
    const settings = change.case === 'all' ? change.value.settings[0] : change.case === 'saved' ? change.value : undefined;
    if (!settings) return;
    records.settings = settings;
    projectSettings(s, settings);
  }, deliver);
  return () => {
    if (binding === records) binding = undefined;
    records.requestFeed.controller.abort();
    records.settingsFeed.controller.abort();
    records.requests.clear();
    records.settings = undefined;
  };
}

/** True when the request watch of the session has delivered its first snapshot. */
export function requestRecordsReady(scope: SessionScope): boolean {
  return !!currentRecords(scope)?.requestFeed.attempt?.initialized;
}

/** The last record of a request that the watch accepted in this session. */
export function currentRequest(scope: SessionScope, requestId: string): RequestRecord | undefined {
  return currentRecords(scope)?.requests.get(requestId);
}

// A successful reply can precede the request watch. Keep every copy of the form locked until it closes.
type QuestionSubmission = { submitted: true; answers?: QuestionAnswer[] } | { submitted: false; error: string };

export function questionSubmission(scope: SessionScope, id: string) {
  return currentRecords(scope)?.submissions.get(id);
}

export function setQuestionSubmission(scope: SessionScope, id: string, result: QuestionSubmission) {
  const record = currentRequest(scope, id);
  if (record?.state === RequestState.OPEN && record.body.case === 'question') {
    currentRecords(scope)?.submissions.set(id, result);
  }
}

/** The permission settings that the watch accepted last in this session. */
export function currentPermissionSettings(scope: SessionScope): PermissionSettings | undefined {
  return currentRecords(scope)?.settings;
}

// ---- answers --------------------------------------------------------------------------

/** The body of `AnswerRequest`, without the request's identifier. */
export interface RequestAnswer {
  answer: MessageInitShape<typeof AnswerRequestRequestSchema>['answer'];
  ruleOption?: number;
}

/** The answer of one question of a form: the indexes of its chosen options, and the owner's own text. */
export interface QuestionReply {
  options: number[]; text?: string;
  /** None of the offered products. */
  none?: boolean;
}

/** The answers of a whole form, one for each question in order. */
export function questionAnswer(replies: readonly QuestionReply[]): RequestAnswer {
  return {
    answer: {
      case: 'answers',
      value: { answers: replies.map(({ options, text, none }) => ({ options: [...options], ...(text !== undefined && { text }), ...(none && { none }) })) },
    },
  };
}

/**
 * Reads an answer of the existing screens for a request from the server.
 *
 * A permission request takes `allow` or `deny`; `always` and `never` also make a rule from the first rule
 * option, and `always:<id>` and `never:<id>` from the named one. A Mode request takes `choice:<id>`, and
 * `allow` or `deny` choose its first allowing or denying choice. A form of one question takes `option:<index>`,
 * or the owner's text, in which the labels of its options are read back as chosen options. Anything else is
 * undefined, and the website sends nothing.
 */
export function readAnswer(record: RequestRecord, optionId: string | null, text?: string): RequestAnswer | undefined {
  const { body } = record;
  if (body.case === 'permission') {
    if (body.value.action === RequestAction.MODE) {
      const choices = body.value.choices;
      const choice = optionId?.startsWith('choice:') ? choices.find((c) => 'choice:' + c.id === optionId)
        : optionId === 'allow' ? choices.find((c) => c.allows)
          : optionId === 'deny' ? choices.find((c) => !c.allows) : undefined;
      return choice && { answer: { case: 'choice', value: choice.id } };
    }
    const [word, id] = (optionId ?? '').split(':');
    const decision = word === 'allow' || word === 'always' ? RequestDecision.ALLOW
      : word === 'deny' || word === 'never' ? RequestDecision.DENY : undefined;
    if (decision === undefined) return undefined;
    const answer: RequestAnswer = { answer: { case: 'decision', value: decision } };
    if (word === 'always' || word === 'never') {
      const rule = id === undefined ? record.ruleOptions[0] : record.ruleOptions.find((option) => String(option.id) === id);
      if (!rule) return undefined;
      answer.ruleOption = rule.id;
    } else if (id !== undefined) {
      return undefined;
    }
    return answer;
  }
  if (body.case !== 'question' || body.value.questions.length !== 1) return undefined;
  const question = body.value.questions[0]!;
  if (optionId?.startsWith('option:')) {
    const index = Number(optionId.slice(7));
    return Number.isInteger(index) && index >= 0 && index < question.options.length
      ? questionAnswer([{ options: [index] }]) : undefined;
  }
  const typed = text?.trim();
  if (optionId !== null || !typed) return undefined;
  // The Questions view sends several choices, and the owner's own words, as one text joined by commas.
  const labels = question.options.map((option) => option.label);
  const whole = labels.indexOf(typed);
  if (whole !== -1) return questionAnswer([{ options: [whole] }]);
  const options: number[] = [];
  const own: string[] = [];
  for (const part of question.multiple ? typed.split(', ') : [typed]) {
    const index = labels.indexOf(part);
    if (index !== -1 && !options.includes(index)) options.push(index);
    else own.push(part);
  }
  return questionAnswer([{ options, ...(own.length && { text: own.join(', ') }) }]);
}

// The contract's sentences of RequestService and of SetAgentLevel, beside those of the other agent actions.
const requestRefusals: Partial<Record<Code, readonly string[]>> = {
  [Code.FailedPrecondition]: ['The request is no longer waiting.', "The level is above the lead's."],
  [Code.InvalidArgument]: ['The answer is not one the request offers.'],
};

/** The sentence that the page shows for a failed answer, change of level or change of settings. */
export function requestActionFailure(error: unknown): string {
  if (error instanceof ConnectError && requestRefusals[error.code]?.includes(error.rawMessage)) return error.rawMessage;
  return agentActionFailure(error);
}

/** Who answered a closed request, for the screens of part 2. */
export function answeredBy(record: RequestRecord): 'owner' | 'rule' | 'level' | 'lead' | undefined {
  const by = record.answer?.by;
  return by === RequestAnswerer.OWNER ? 'owner' : by === RequestAnswerer.RULE ? 'rule' : by === RequestAnswerer.LEVEL ? 'level'
    : by === RequestAnswerer.LEAD ? 'lead' : undefined;
}
