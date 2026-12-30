// Title: ThreadView product demo
import { threadRows, mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { ThreadView } from '../../../../client/ui/src/thread';

function App(){const a=store.state.agents[0];const rows:any=threadRows(a);return <>{[['page','page',rows],['column','column',rows],['empty','page',[]]].map(([name,layout,items])=><Variant name={name}><ThreadView rows={items} layout={layout} center={layout==='page'} label="Sample thread" empty="No sample messages" resetKey={name}/></Variant>)}</>; }
mount('ThreadView', App, "The sample thread uses local rows, without a live history watch. Busy is omitted because no product caller uses it.");
