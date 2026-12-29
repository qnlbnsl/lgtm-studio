// Title: AssignmentLabel product demo
import { assignmentState, mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { AssignmentLabel } from '../../../../client/ui/src/work-label';

function App(){const s=useStore();const [review,set]=useState(false);const base=s.agents[0];const agent={...base,id:'sample-assigned',project:'console'};const state=assignmentState(s,agent,review);return <><p>The fixture control changes the held task that the product resolves.</p><button id="assignment" class="btn" onClick={()=>set(!review)}>Change sample assignment</button>{base&&['assigned','fallback','empty'].map(name=><Variant name={name}><AssignmentLabel s={state} agent={name==='assigned'?agent:{...base,id:'sample-'+name,assignmentTaskId:undefined,assignmentLabel:name==='fallback'?'Review the sample plan':'',state:name==='empty'?'idle':'working',role:'builder'}}/></Variant>)}</>; }
mount('AssignmentLabel', App, "The assigned label navigates to its product destination.");
