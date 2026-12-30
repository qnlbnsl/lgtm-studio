// Title: LGTM Studio product icons
import { render } from 'preact';
import { Icon } from '../../../../client/ui/src/lib';
import { ICONS } from '../../../../client/ui/src/icons';
import { demo } from '../../host/demo';
await demo();
render(<main data-state="icons" style="overflow:auto;height:100vh;padding:24px"><h1>Product icons</h1><p id="icon-name" data-state="selection" aria-live="polite">Choose an icon</p><div style="display:flex;flex-wrap:wrap;gap:12px">{Object.keys(ICONS).sort().map(name => <button data-state={'icon-' + name} title={name} aria-label={name} style="display:grid;justify-items:center;gap:8px;width:120px;padding:12px;border:1px solid var(--color-line)" onClick={() => { document.getElementById('icon-name')!.textContent = name; }}><Icon name={name} size={24}/><span>{name}</span></button>)}</div></main>, document.getElementById('app')!);
