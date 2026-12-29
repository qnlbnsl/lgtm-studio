import { render } from 'preact';
import { demo } from '../../host/demo';
import { workspace } from '../../records/shared-work';
export { merge, triggerData, triggerSnapshot, threadRows, contextAgent, assignmentState, standingFor } from '../../records/shared-work';
export const server = workspace();
export const {store, session} = await demo({server});
await new Promise(resolve => setTimeout(resolve, 150));
export function Variant({name, children}) { return <section data-state={name} style="width:min(900px,100%);padding:24px;margin:12px 0 32px;border:1px solid var(--color-line);overflow:visible"><h2 style="margin-bottom:24px">{name}</h2>{children}</section>; }
export function mount(title, App, note = '') { render(<main style="height:100vh;overflow:auto;padding:32px"><h1>{title}</h1><p>Interactive product component with invented local records. {note}</p><App /></main>, document.getElementById('app')); }
