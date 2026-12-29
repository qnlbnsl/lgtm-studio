// Title: MainBranch product demo
import { mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { MainBranch } from '../../../../client/ui/src/screens/main-branch';

function App(){const s=useStore();const r=s.repos[0];return <>{r&&<><Variant name="current"><MainBranch r={r}/></Variant><Variant name="disabled"><MainBranch r={r} disabled/></Variant></>}</>; }
mount('MainBranch', App, "");
