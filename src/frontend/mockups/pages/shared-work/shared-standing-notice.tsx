// Title: StandingNotice product demo
import { standingFor, mount, Variant, store, session, server, merge, triggerData } from './demo.jsx';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { StandingNotice } from '../../../../client/ui/src/sign-in-notice';
import { useSignIns } from '../../../../client/ui/src/server/signins';
import { DialogHost } from '../../../../client/ui/src/ui';

function App(){const s=useStore();const {rows}=useSignIns(session);return <>{['refused','signed_out','off','never','machine_only','errored','checking','unknown'].map(name=><Variant name={name.replace('_','-')}><StandingNotice s={s} scope={session} standing={standingFor(name,rows)}/></Variant>)}<p>Works, absent standing, and absent session deliberately render no notice.</p><DialogHost s={s}/></>; }
mount('StandingNotice', App, "Check again and Turn on update the saved sign-in records. Account registration is intentionally empty; Sign in opens the product dialog with no matching method. Other registration calls without an answer appear in the gap list.");
