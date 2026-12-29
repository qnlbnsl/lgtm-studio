import { render } from 'preact';
import { useState } from 'preact/hooks';
import { useStore } from '../../../../client/ui/src/lib';
import { demo } from '../../host/demo';
import { contentWorkspace } from '../../records/shared-content';
import { ListResizer, Paras } from '../../../../client/ui/src/ui';
import './demo.css';
const { store } = await demo({ server: contentWorkspace() });
const pic = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="64"><rect width="96" height="64" fill="#599b6a"/><circle cx="48" cy="32" r="20" fill="#f0d680"/></svg>');
const seed = [
  { id: 'notes', name: 'garden.txt', size: 240, note: 'Sample document' },
  { id: 'pic', name: 'garden.svg', size: 4200, image: true, url: pic, small: { size: 800, url: pic, name: 'garden-small.svg' } },
];
const markdown = '# Garden notes\n\nA **bold** idea, *soft* leaves, ~~old~~ and `seed` with [notes](./garden.txt), https://example.invalid and [[task:sample|Sample task]].\n\n> Plant in spring.\n\n- Water\n  - Check soil\n\n1. Sow\n2. Wait\n\n| Plant | Count |\n| --- | ---: |\n| Mint | 3 |\n\n---\n\n```sh\nprintf garden\n```\n\nControl: \u202e';
function LiveList() { const s = useStore(); return <div class="resize-sample" style={{ width: (s.prefs.listWidth ?? 320) + 'px' }}><p>ListResizer: drag or press Home to reset.</p><ListResizer s={s} fallback={320} /></div>; }
export function mount(kind, Product) {
  function Page() {
    const [message, say] = useState('Choose a demo control.');
    const [open, setOpen] = useState('');
    const [width, setWidth] = useState(320);
    const [files, setFiles] = useState(seed);
    const [workingFiles, setWorkingFiles] = useState([{ ...seed[1], working: true, small: undefined }]);
    const [originalFiles, setOriginalFiles] = useState([{ ...seed[1], useOriginal: true }]);
    const [changed, change] = useState(false);
    const [toasts, setToasts] = useState([]);
    const state = (name, children) => <section class="content-state" data-state={name}><h2>{name}</h2>{children}</section>;
    const button = (id, label, fn) => <button class="btn" id={id} onClick={fn}>{label}</button>;
    const close = () => { setOpen(''); say('Dialog closed.'); };
    const dialogSizes = ['default', 'narrow', 'wide', 'folder-picker', 'new-project', 'track', 'signin-wide', 'addons-sheet', 'model-editor', 'model-sheet', 'context', 'team-review-dialog', 'sm', 'wfb-next-sheet'];
    return <main class="content-demo"><h1>{kind.replace('shared-', '')}</h1><p>Unchanged product components with invented local data. Field and dusk use the product themes.</p><p id="demo-result" role="status">{message}</p>
      {kind === 'shared-menu' && <>{state('closed', <Product trigger="Open sample menu" class="btn" items={[{ label: 'Choose mint', onSelect: () => say('Mint selected.') }]} />)}{state('disabled', <Product trigger="Disabled sample" class="btn" disabled items={[]} />)}{['start', 'end', 'top', 'right'].map(placement => state('menu-' + placement, <Product trigger={'Open ' + placement} class="btn" align={placement === 'end' ? 'end' : 'start'} side={placement === 'top' || placement === 'right' ? placement : 'bottom'} header={<div class="menu-label">Sample actions</div>} items={[
        { heading: 'Garden' }, { label: 'Choose mint', icon: 'check', onSelect: () => say('Mint selected.') },
        { label: 'Selected', checked: true, onSelect: () => say('Selected option chosen.') }, { label: 'Other', checked: false },
        { sep: true }, { label: 'Hint', hint: 'Sample explanation', onSelect: () => say('Hint selected.') },
        { label: 'Unavailable', disabled: true, why: 'Disabled sample' }, { label: 'Remove', danger: true, sub: 'Sample', onSelect: () => say('Removed sample.') },
      ]} />))}</>}
      {kind === 'shared-dialog' && <><p>The sm class uses the default dialog width. The workflow next sheet uses its bottom-sheet layout at widths of 860px or less. Its phone layout is shown only on this page, because the drawing records laptop width.</p>{dialogSizes.map(size => state('dialog-' + size, <>{button('open-' + size, 'Open ' + size, () => setOpen(size))}{open === size && <div class={size === 'model-sheet' ? 'models-page' : undefined} data-layout={size === 'model-sheet' ? 'sheet' : undefined}><Product title={'Sample ' + size} size={size === 'default' || size === 'context' ? undefined : size} context={['addons-sheet', 'model-sheet', 'context'].includes(size) ? 'Garden workspace' : undefined} onClose={close} onSubmit={close} foot={<button class="btn primary" type="submit">Save sample</button>}><div class="content-dialog-body"><p>A sample dialog with a footer and form submission.</p><input class="input" aria-label="Sample name" value="Garden" />{size === 'signin-wide' && <section class="signin-terminal"><p>Local terminal layout sample. No terminal session is started.</p><code>sample sign-in</code></section>}</div></Product></div>}</>))}</>}
      {kind === 'shared-toasts' && <>{button('demo-click', 'Show success and error', () => setToasts([{ id: 'ok', text: 'Sample saved.', tone: 'success' }, { id: 'bad', text: 'Sample could not save.', tone: 'error' }]))}<p>Toasts appear at the top right after you click Show success and error. The box below labels their fixed-position stack.</p>{state('notifications', <Product s={{ ...store.state, toasts }} />)}</>}
      {kind === 'shared-resizer' && <>{button('demo-click', 'Reset widths to 240', () => { setWidth(240); store.state.prefs.listWidth = 240; say('Widths reset to 240 pixels.'); })}{['left', 'right'].map(side => state(side, <div class="resize-sample" style={{ width: width + 'px' }}><p>Width: {width}px. Drag the edge or use arrow keys.</p><Product side={side} value={width} min={200} max={520} reset={320} label={'Resize ' + side} onChange={setWidth} /></div>))}{state('list', <LiveList />)}</>}
      {kind === 'shared-rich' && <>{state('active', <div class="mc-prose"><Product mode="active" text={markdown} pid="sample" onCommand={cmd => say('Terminal sample: ' + cmd)} /></div>)}{state('inert', <div class="mc-prose"><Product mode="inert" text={markdown} /></div>)}</>}
      {kind === 'shared-cited' && <>{button('demo-click', 'Change sample citation', () => change(!changed))}{state('citation', <p><Product text={(changed ? 'Updated' : 'Sample') + ' [1] uses `garden`.'} /></p>)}{state('paragraphs', <section class="qc-part"><Paras list={['A sample paragraph [2].', 'Another with `mint`.']} /></section>)}{state('single-paragraph', <section class="qc-part"><Paras list="A single paragraph [3]." /></section>)}</>}
      {kind === 'shared-code-box' && <>{state('text', <Product label="sample command" text="printf garden" />)}{state('children', <Product label="sample changes" copyText="+ mint"><span class="success-text">+ mint</span></Product>)}</>}
      {kind === 'shared-tool-body' && <>{state('raw', <Product raw="sample inspect garden" />)}{state('output', <Product details={[{ label: 'Output', text: Array.from({ length: 30 }, (_, n) => 'Sample output line ' + (n + 1)).join('\n'), note: 'Long local output expands.' }]} />)}{state('diff', <Product details={[{ label: 'Diff', kind: 'diff', text: '@@ -1 +1 @@\n-old mint\n+new mint' }]} />)}</>}
      {kind === 'shared-attachments' && <>{button('restore', 'Restore sample files', () => { setFiles(seed); setWorkingFiles([{ ...seed[1], working: true, small: undefined }]); setOriginalFiles([{ ...seed[1], useOriginal: true }]); })}{state('draft', <Product files={files} onRemove={id => { setFiles(files.filter(f => f.id !== id)); say('Removed ' + id); }} onOriginal={id => setFiles(files.map(f => f.id === id ? { ...f, useOriginal: !f.useOriginal } : f))} />)}{state('sent', <Product files={seed} sent />)}{state('working', <Product files={workingFiles} onRemove={id => setWorkingFiles(workingFiles.filter(f => f.id !== id))} onOriginal={id => setWorkingFiles(workingFiles.map(f => f.id === id ? { ...f, useOriginal: !f.useOriginal } : f))} />)}{state('original', <Product files={originalFiles} onRemove={id => setOriginalFiles(originalFiles.filter(f => f.id !== id))} onOriginal={id => setOriginalFiles(originalFiles.map(f => f.id === id ? { ...f, useOriginal: !f.useOriginal } : f))} />)}</>}
      {kind === 'shared-diff-view' && <>{button('demo-click', 'Compare next revision', () => change(!changed))}{state('changes', <Product before={"Garden\nold mint\nsoil"} after={'Garden\n' + (changed ? 'basil' : 'new mint') + '\nsoil'} label="Sample changes" />)}{state('unchanged', <Product before="Garden" after="Garden" label="Unchanged sample" />)}</>}
      {kind === 'shared-code-editor' && <>{button('demo-click', changed ? 'Turn line wrapping off' : 'Turn line wrapping on', () => change(!changed))}{state('editable', <Product doc={'const garden = "' + 'A long sample line to demonstrate horizontal scrolling and optional line wrapping. '.repeat(4) + '";\n'} path="garden.ts" wrap={changed} onChange={() => say('Sample document edited.')} onSave={() => say('Sample document saved locally.')} />)}{state('read-only', <Product doc={"# Sample garden\nRead only mint."} path="garden.md" readOnly />)}{state('linked-line', <Product doc={"# Sample garden\nLinked mint."} path="linked.md" readOnly line={2} />)}{state('wrapped', <Product doc={'A long sample garden line. '.repeat(32)} path="wrapped.txt" wrap />)}</>}
      {kind === 'shared-folder-picker' && <><p>The loading fixture waits for cancellation or the product’s 30-second request timeout. Error and cut use explicit local replies.</p>{['folders', 'empty', 'offline', 'loading', 'error', 'cut'].map(variant => state(variant, <>{button('open-' + variant, 'Browse ' + variant, () => setOpen(variant))}{open === variant && <Product title="Choose a sample folder" initialPath={['empty', 'loading', 'error', 'cut'].includes(variant) ? '/sample/' + variant : '/sample'} machine={{ ...store.state.machines[0], status: variant === 'offline' ? 'offline' : 'online' }} onPick={path => { say('Selected ' + path); return ''; }} onClose={() => setOpen('')} />}</>))}</>}
    </main>;
  }
  render(<Page />, document.getElementById('app'));
}
