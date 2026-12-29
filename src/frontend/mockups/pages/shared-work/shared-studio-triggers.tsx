// Title: StudioTriggers product demo
import { mount, Variant, triggerData, triggerSnapshot } from './demo.jsx';
import { useState } from 'preact/hooks';
import { StudioTriggers } from '../../../../client/ui/src/screens/studio-triggers';
function Saved({name}: {name: string}) {
  const [revision, refresh] = useState(0);
  const component = <StudioTriggers key={revision} data={triggerSnapshot(name)} disabled={false} folder={'sample-'+name} refresh={() => refresh(revision+1)}/>;
  return <Variant name={name}>{name === 'withdraw' ? <div>{component}</div> : component}</Variant>;
}
function App() {
  const [items, setItems] = useState([]);
  return <>
    <Variant name="staged"><StudioTriggers data={triggerData} disabled={false} staged={items} stage={setItems}/></Variant>
    {['approve','withdraw','save','locked'].map(name => <Saved name={name}/>)}
    <Variant name="disabled"><StudioTriggers data={triggerData} disabled/></Variant>
    <Variant name="missing"><StudioTriggers data={{...triggerData,inventory:{...triggerData.inventory,actionTriggers:[{event:'studio:task_completed',workflow:'missing.json'}]}}} disabled={false} stage={() => {}}/></Variant>
    <Variant name="empty"><StudioTriggers data={{...triggerData,inventory:{...triggerData.inventory,studioWorkflows:[]}}} disabled={false}/></Variant>
  </>;
}
mount('StudioTriggers', App, 'Staged changes belong to an import. Approve, Withdraw and Save use invented local folders, update local setup records, and refresh the product component. Locked shows a changed setup that must be scanned again.');
