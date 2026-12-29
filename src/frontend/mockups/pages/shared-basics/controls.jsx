// Local demo composition only. All reusable controls are imported from the product.
import { render } from 'preact';
import { useState } from 'preact/hooks';
import { demo } from '../../host/demo';
import { Avatar, OwnerAvatar, AgentLine, StateWord, Kbd, Tabs, Back, Empty, NotConnected, SettingHelp, Menu } from '../../../../client/ui/src/ui';
import { Switch, Section } from '../../../../client/ui/src/screens/service';
import { Icon } from '../../../../client/ui/src/lib';
import definitions from './definitions.json';

// Each row preserves a requested product occurrence. Undefined uses Icon's default size.
const iconButtons = [
  ['plus', 'plus', 'icon-btn sm', 14],
  ['table-2', 'table-2', 'icon-btn sm', 14, '/projects'],
  ['filter', 'filter', 'icon-btn sm', 13],
  ['settings', 'settings', 'icon-btn', 15, '/settings'],
  ['log-out', 'log-out', 'icon-btn', 15],
  ['panel-left', 'panel-left', 'icon-btn', 16],
  ['ellipsis', 'ellipsis', 'icon-btn', 16],
  ['ellipsis-sm', 'ellipsis', 'icon-btn sm', 15],
  ['x', 'x', 'icon-btn', undefined],
  ['refresh-cw', 'refresh-cw', 'icon-btn', 14],
  ['minus', 'minus', 'icon-btn sm', 14],
];

export async function mount(id) {
  const { store } = await demo();
  const definition = definitions.find(d => d.id === id);
  // Seed a same-document history entry for the real Back component.
  if (id === 'shared-back') {
    history.replaceState({ i: 0 }, '', location.pathname + location.search + '#/machines');
    history.pushState({ i: 1, from: '#/machines' }, '', location.pathname + location.search + '#/home');
    dispatchEvent(new HashChangeEvent('hashchange'));
  }
  const agent = (role = 'builder', state = 'idle', id = 'sample-agent', project = 'sample-project') => ({ id, project, team:role === 'team-lead' ? 'sample-lead-team' : null, role, name:'Sample builder', state, ...(state === 'waiting' ? { dialog: 'Sample question' } : {}), harness:'codex', subscription:null, model:'sample', effort:null, permission:'default', activity:'', task:null, context:0, turns:0, tokens:0, workState:'', startedAt:0 });
  if (id === 'shared-avatar') {
    const stopped = agent('builder', 'stopped', 'sample-stopped-agent', 'waiting-fixture-project');
    store.state.agents = [stopped];
    store.state.requests = [{ id:'sample-open-request', agent:stopped.id, project:stopped.project, kind:'question', status:'open', title:'A sample question', createdAt:0 }];
  }
  function Page() {
    const [message, setMessage] = useState('Choose a sample control.');
    const [changes, setChanges] = useState(0);
    const [switches, setSwitches] = useState({});
    const [segment, setSegment] = useState('First');
    const [tab, setTab] = useState('current');
    const respond = name => { setChanges(n => n + 1); setMessage('Selected ' + name); };
    function control(name) {
      const v = name === 'default' ? '' : name;
      switch(id) {
        case 'shared-input': return <input class={name.startsWith('mono') ? 'input mono' : 'input'} aria-label={'Sample '+name} placeholder="Sample value" defaultValue={name.includes('placeholder') ? '' : 'Invented value'} disabled={name === 'disabled'} onInput={e => respond(name + ': ' + e.currentTarget.value)}/>;
        case 'shared-bell': return <Menu class="icon-btn bell" label={name === 'none' ? 'Sample notifications' : '4 · Sample notifications'} align="end" width={360}
          trigger={<><Icon name="bell" size={16}/>{name !== 'none' && <span class={'count '+name}>4</span>}</>}
          items={['Sample invitation', 'Sample report', 'Sample request'].map((label, i) => ({id:String(i), label, onSelect:() => respond(label)}))}/>;
        case 'shared-icon-button': {
          const [, icon, cls, size, to] = iconButtons.find(row => row[0] === name);
          const glyph = <Icon name={icon} size={size}/>;
          return to ? <a class={cls} href={'#'+to} aria-label={'Sample '+name}>{glyph}</a> : <button type="button" class={cls} aria-label={'Sample '+name}>{glyph}</button>;
        }
        case 'shared-button': return <button class={'btn ' + (v === 'disabled' || v === 'aria-disabled' || v === 'pressed' || v === 'focus' || v === 'hover' ? '' : v === 'icon-sm' ? 'icon sm' : v.replaceAll('-', ' '))} aria-label={v.includes('icon') ? 'Add sample' : undefined} disabled={v === 'disabled'} aria-disabled={v === 'aria-disabled' ? 'true' : undefined} aria-pressed={v === 'pressed' ? 'true' : undefined}>{v.includes('icon') ? <Icon name="plus" size={14}/> : 'Sample action'}</button>;
        case 'shared-segmented': return <div class="seg" role="group" aria-label={'Sample '+name}>{['First','Second'].map(n => <button type="button" aria-pressed={segment === n} onClick={() => setSegment(n)}>{name === 'icon' && <Icon name={n === 'First' ? 'clipboard-list' : 'inbox'} size={13}/>} {n}{name === 'count' && <span class="seg-n">4</span>}</button>)}</div>;
        case 'shared-badge': return <span class={'badge '+v}>Sample badge</span>;
        case 'shared-count': return <span class={'count '+v}>4</span>;
        case 'shared-tag': return <span class={'tag '+v}>sample-branch</span>;
        case 'shared-status-dot': return <i class={'dot '+v.replaceAll('-', ' ')} style="display:inline-block" aria-label={name}/>;
        case 'shared-field': return <div class="field"><label for={'input-'+name}>Sample field</label>{v.startsWith('select') ? <select id={'input-'+name} class={'select '+(v === 'select-large' ? 'lg' : '')}><option value="first">First sample</option><option value="second">Second sample</option></select> : v === 'textarea' ? <textarea id={'input-'+name} class="textarea" defaultValue="Invented multiline value"/> : <input id={'input-'+name} class={'input '+(v === 'large' ? 'lg' : v === 'number' ? 'num-field' : v === 'invalid' ? 'invalid' : '')} type={v === 'number' ? 'number' : 'text'} placeholder="Sample value" defaultValue={v === 'placeholder' ? '' : v === 'number' ? '4' : 'Invented value'} disabled={v === 'disabled' || v === 'auth-disabled'} onInput={() => respond(name)}/>} {v === 'hint' && <span class="hint">A local sample hint.</span>}{v === 'error' && <span class="error">A local validation example.</span>}</div>;
        case 'shared-checkbox': return <label class="check"><input type="checkbox" defaultChecked={v.includes('checked') && !v.includes('unchecked')} disabled={v.includes('disabled')}/>Sample choice</label>;
        case 'shared-switch': return <Switch on={switches[name] ?? name.startsWith('on')} disabled={name.includes('disabled')} label={'Sample '+name} onChange={on => setSwitches(s => ({...s,[name]:on}))}/>;
        case 'shared-section': return <Section title="Sample section" sub={name === 'subtitle' ? 'A local subtitle' : undefined} action={name === 'action' ? <button class="btn sm">Sample action</button> : undefined}>{name === 'content' && <p>Invented section content.</p>}</Section>;
        case 'shared-setting-help': return <SettingHelp label="Sample setting">This setting is a local sample. No service is called.</SettingHelp>;
        case 'shared-avatar': {
          const parts = name.split('-size-');
          const role = parts[0]; const size = parts[1] === 'default' ? undefined : parts[1];
          const st = role === 'status-stopped-waiting' ? 'stopped' : role.startsWith('status-') ? role.slice(7) : 'idle';
          return <Avatar agent={role === 'missing' ? null : agent(role.startsWith('status-') || role === 'no-status' ? 'builder' : role, st, role === 'status-stopped-waiting' ? 'sample-stopped-agent' : 'sample-agent', role === 'status-stopped-waiting' ? 'waiting-fixture-project' : 'sample-project')} s={store.state} size={size} status={role !== 'no-status'}/>;
        }
        case 'shared-owner-avatar': return <OwnerAvatar size={v || undefined}/>;
        case 'shared-agent-line': return <AgentLine s={{...store.state, teams:name === 'with-team' ? [{id:'sample-team',name:'Sample team'}] : []}} agent={{...agent(),team:name === 'with-team' ? 'sample-team' : null}} link={name !== 'plain'}/>;
        case 'shared-state-word': return <StateWord status={{word:'Sample '+name,tone:v || null}}/>;
        case 'shared-kbd': return <Kbd k="K"/>;
        case 'shared-tabs': return <Tabs tabs={[{id:name,label:'Sample '+name,icon:name === 'icon' || name === 'short' ? 'house' : undefined,short:name === 'short', count:['count','warn','error'].includes(name) ? 4 : undefined,tone:['warn','error'].includes(name) ? name : null}]} current={name === 'current' || tab === name ? name : null} base="/sample/"/>;
        case 'shared-back': return <Back path={name === 'same-view' ? '/machines' : '/home'} or={<a class="icon-btn" aria-label="Sample parent" href="#/home"><Icon name="arrow-left" size={15}/></a>}/>;
        case 'shared-empty': return <Empty title="No sample items" icon={name === 'icon' ? 'inbox' : undefined}>{name === 'description' ? 'A local sample has no entries.' : undefined}</Empty>;
        case 'shared-not-connected': return <NotConnected what="Sample service"/>;
      }
    }
    return <main style="overflow:auto;height:100vh;padding:32px"><h1>{definition.name}</h1><p>{definition.standIn ? 'Stand-in: the product has no reusable component for this control' : 'Uses the product component directly.'}</p><p>Invented data. Click a control to see local feedback. Links stay in this demo.</p>{id === 'shared-back' && <p>Local browser history is seeded from Machines to Home. The same-view example shows the product’s parent-arrow fallback.</p>}{id === 'shared-kbd' && <p>The modifier follows the browser platform: Command on macOS, Ctrl elsewhere.</p>}{definition.notes && <p>{definition.notes}</p>}<p id="demo-feedback" aria-live="polite">{message} · {changes} clicks</p><div style="display:grid;gap:20px;grid-template-columns:repeat(auto-fit,minmax(310px,1fr));align-items:start">{definition.variants.map(name => <article style="padding:20px;min-height:100px;overflow:visible;border:1px solid var(--color-line);border-radius:8px"><h2 style="font-size:14px;margin-bottom:16px">{name}</h2><div data-state={name} class={id === 'shared-field' && ['invalid','auth-disabled'].includes(name) ? 'auth' : undefined} style={id === 'shared-tabs' ? 'display:flex;min-height:var(--tabrow);padding:0;overflow:visible' : id === 'shared-setting-help' ? 'display:inline-block;padding:12px;width:296px;min-height:180px;overflow:visible' : id === 'shared-avatar' || (name === 'focus' && id !== 'shared-field') || id === 'shared-status-dot' ? 'display:inline-flex;padding:12px;min-height:40px;overflow:visible' : 'display:block;height:auto;min-height:0;overflow:visible;background:none;padding:12px'} onClick={e => { if(e.target.closest('a')) { e.preventDefault(); setTab(name); } respond(name); }}>{control(name)}</div></article>)}</div></main>;
  }
  render(<Page/>,document.getElementById('app'));
}
