// Title: ChatConversation product demo
import { mount, Variant } from './demo.jsx';
import { useStore } from '../../../../client/ui/src/lib';
import { ChatConversation } from '../../../../client/ui/src/screens/scoped-chat';
import { create } from '@bufbuild/protobuf';
import { ChatSchema, ChatScope, ChatState } from '@lgtm/api/chats';
function App() {
  const s = useStore();
  return <>{['full','compact','closed','promoting','without-composer','loading'].map(name => <Variant name={name}>
    <ChatConversation s={s} compact={name === 'compact' || name === 'without-composer'} hideComposer={name === 'without-composer'}
      chat={create(ChatSchema, {id:'sample-chat-'+name, agentId:'chat-agent-'+name, title:'Sample repository conversation', repositoryId:'lgtm', scope:ChatScope.REPOSITORY,
        state:name === 'closed' && ['stopped','failed'].includes(s.chatAgents?.get('chat-agent-closed')?.state ?? '') ? ChatState.CLOSED : name === 'promoting' ? ChatState.PROMOTING : ChatState.OPEN})}/>
  </Variant>)}</>;
}
mount('ChatConversation', App, 'Closed conversations have no voice control. Without-composer is the compact architecture ask layout. Loading deliberately has no agent record and offers Retry. The other conversations use saved agents and workspace thread records. Promotion submission has no fixture answer and appears as a gap if used.');
