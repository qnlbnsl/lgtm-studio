// Title: Composer product demo
import { mount, Variant, session } from './demo.jsx';
import { useEffect, useMemo } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { Composer, useRealLeadActions } from '../../../../client/ui/src/ui';
import { shownAgent } from '../../../../client/ui/src/screens/chat';
import { followLeadThread } from '../../../../client/ui/src/server/agent-thread';
function Sample({name}: {name: string}) {
  const s = useStore();
  const agentId = 'composer-' + name;
  const thread = useMemo(() => followLeadThread(session, agentId), [agentId]);
  useEffect(() => () => thread.close(), [thread]);
  const actions = useRealLeadActions(session, agentId, thread);
  useEffect(() => actions.setDraft('A sample message for this conversation.'), [agentId]);
  const display = {...s, agents:s.agents.map(agent => agent.id === agentId ? shownAgent(agent, thread.read().eligibleAgent) : agent)};
  const component = <Composer s={display} agentId={agentId} center={name === 'center'} leadActions={actions}/>;
  return <Variant name={name}>{name === 'center' ? component : <div class="mc-box"><div class="mc-unit">{component}</div></div>}</Variant>;
}
function App() { return <>{['normal','center','working','stopped','failed'].map(name => <Sample name={name}/>)}</>; }
mount('Composer', App, 'Each sample uses a saved agent record and a watched thread. Resume, Send and Stop update local records. The product accepts bare but does not use it at present; the conversation border comes from its mc-box and mc-unit layout. File uploads have no sample answer and appear in the gap list if used.');
