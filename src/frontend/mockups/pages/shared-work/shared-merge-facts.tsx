// Title: MergeFacts product demo
import { mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { MergeFacts } from '../../../../client/ui/src/ui';

function App(){ const [conflicts,set]=useState(0); return <><p>This read-only component follows its evidence props. The fixture control changes those props.</p><button id="evidence" class="btn" onClick={()=>set(conflicts?0:2)}>Toggle conflict evidence</button>{[['clean',conflicts,true],['conflicts',2,false],['unchecked',null,false]].map(([name,n,ok])=><Variant name={name}><MergeFacts s={store.state} r={merge(n,ok)}/></Variant>)}</>; }
mount('MergeFacts', App, "");
