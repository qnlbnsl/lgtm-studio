// Title: ContextMeter product demo
import { contextAgent, mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { ContextMeter } from '../../../../client/ui/src/ui';

function App(){const base=store.state.agents[0];return <>{[['pending',undefined],['normal',32],['warning',92],['target',65]].map(([name,context])=><Variant name={name}><ContextMeter a={contextAgent(base,name,context)}/></Variant>)}</>; }
mount('ContextMeter', App, "");
