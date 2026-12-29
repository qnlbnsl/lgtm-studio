// Title: ApprovalRoles product demo
import { mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { ApprovalRoles } from '../../../../client/ui/src/screens/tests';

function App(){const [value,set]=useState({runsAgents:true,runsTests:true,runsPreviews:true});return <><output aria-live="polite">{Object.entries(value).filter(([,v])=>v).map(([k])=>k).join(", ") || "No roles selected"}</output>{[['enabled',value],['off',{runsAgents:false,runsTests:false,runsPreviews:false}]].map(([name,v])=><Variant name={name}><ApprovalRoles value={v} onChange={set}/></Variant>)}</>; }
mount('ApprovalRoles', App, "");
