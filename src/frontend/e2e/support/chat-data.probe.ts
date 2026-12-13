import { createElement, render } from 'preact';
import { ChatScope } from '@lgtm/api/chats';
import { emptyState } from '../../src/data';
import { store, useStore } from '../../src/lib';
import { answerPromotion, createChat, promotionAwaitingJoin, proposePromotion, renameChat, setReadUp, useChats, useReadUp, type ChatParent } from '../../src/server/chats';
import { changeServer, connect, start, stop } from '../../src/server/sync';
import type { State } from '../../src/types';

const host = document.createElement('div');
const parent = { scope: ChatScope.REPOSITORY, repositoryId: 'repo' };
let first: ReturnType<typeof useChats>;
let second: ReturnType<typeof useChats>;
let summary: ReturnType<typeof useReadUp>;

function Readers({ other }: { other: ChatParent }) {
  useStore();
  first = useChats(parent);
  second = useChats(other);
  summary = useReadUp(parent.repositoryId);
  return null;
}

const probe = {
  async start(address: string) {
    store.state = Object.assign(emptyState(), { terminal: { byProject: {}, fontSize: 13 } }) as State;
    changeServer();
    start(() => {});
    await connect(address);
    probe.mount();
  },
  mount(other: ChatParent = parent) { render(createElement(Readers, { other }), host); },
  refresh() { first.refresh(); second.refresh(); },
  current() {
    return {
      first: first.chats.map((chat) => chat.title), second: second.chats.map((chat) => chat.title),
      output: store.state.chatAgents?.get('agent')?.lastOutputAt,
      loading: second.loading, error: second.error, summary: summary.text,
      promotion: first.chats[0]?.promotion?.id, waiting: promotionAwaitingJoin('new-project'),
      toasts: store.state.toasts.map(({ text }) => text),
    };
  },
  rename(title: string) { return renameChat(first.chats[0]!, title); },
  create(text: string) { return createChat(parent, text).then((chat) => chat?.id); },
  save(text: string) { return setReadUp(parent.repositoryId, text, summary.text); },
  propose() { return proposePromotion(first.chats[0]!, 'Build it'); },
  accept() { return answerPromotion(first.chats[0]!, first.chats[0]!.promotion!.id, true, 'Build and verify it'); },
  connect,
  stop() { render(null, host); stop(); },
};

declare global {
  interface Window { chatData: typeof probe }
}

window.chatData = probe;
