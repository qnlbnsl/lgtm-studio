// Title: WorkLabel product demo
import { mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { WorkLabel } from '../../../../client/ui/src/work-label';

function App(){const [title,set]=useState('Build the sample thread');return <><p>This read-only label follows its props. Rename the fixture to see every label update.</p><button id="rename-work" class="btn" onClick={()=>set(title==='Build the sample thread'?'Review the sample thread':'Build the sample thread')}>Rename sample work</button>{[['linked',{to:'/p/console',number:'S01-2'}],['numbered',{number:'S01-2'}],['plain',{}]].map(([name,props])=><Variant name={name}><WorkLabel title={title} {...props}/></Variant>)}</>; }
mount('WorkLabel', App, "The label is a navigation link. Its click updates the product route.");
