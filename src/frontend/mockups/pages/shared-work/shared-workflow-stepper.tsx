// Title: WorkflowStepper product demo
import { mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { WorkflowStepper } from '../../../../client/ui/src/screens/workflows/stepper';

function App(){const [value,set]=useState(3);return <>{[['normal',value,false],['minimum',1,false],['maximum',5,false],['unset',undefined,false],['disabled',3,true]].map(([name,n,disabled])=><Variant name={name}><WorkflowStepper label="Builders" value={n} min={1} max={5} unit="builders" disabled={disabled} onChange={set}/></Variant>)}</>; }
mount('WorkflowStepper', App, "");
