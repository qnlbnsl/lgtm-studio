import { sampleFrame } from '../host/runtime';
import { workspace } from './shared';
import { MockupService, MockStatus, ScreenKind, FieldMatch } from '@lgtm/api/mockups';
import { CheckoutKind, FileEntryKind, FileKind, RepositorySetupRead, FileService } from '@lgtm/api/checkouts';
import { SignInService, SignInMachineState } from '@lgtm/api/signins';
import { UsageService } from '@lgtm/api/usage';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';

/** Invented records for the unchanged Design views. No remote service is used. */
export function designMockups(state = '') {
  const server = workspace();
  // The shared factory intentionally exposes only its default discovery list.
  (server as any).services.push(MockupService);
  server.set(SignInService.method.watchSignIns, server.list<any>(SignInService.method.watchSignIns).map(row => ({ ...row, machines: row.machines.map((machine: any) => ({ ...machine, state: SignInMachineState.WORKS, preferred: true, description: { signedIn: true }, checkedAt: timestampFromMs(Date.now()) })) })));
  const at = timestampFromMs(Date.now() - 3600000);
  const comments = [{ id: 'question', at, text: 'Could the collection filter be clearer?' },
    { id: 'reply', at, text: 'Added a labelled filter in revision 2.', agentId: 'console-lead', replyTo: 'question', rev: 2 }];
  const screens = [
    { id: 'collection', name: 'Collection', kind: ScreenKind.DESKTOP, status: MockStatus.CHANGED, rev: 2, states: ['Empty'], updatedAt: at, note: 'An invented reading collection.', comments },
    { id: 'reader', name: 'Reader', kind: ScreenKind.PHONE, status: MockStatus.DRAFT, rev: 1, updatedAt: at, comments: [] },
    { id: 'preferences', name: 'Preferences', kind: ScreenKind.DESKTOP, status: MockStatus.APPROVED, rev: 1, updatedAt: at, comments: [] },
  ];
  const record: any = { revision: 2, screens, changes: [
    { id: 'filter-change', screenId: 'collection', fromRev: 1, toRev: 2, at, agentId: 'console-lead', seen: false },
    { id: 'reader-change', screenId: 'reader', fromRev: 0, toRev: 1, at, agentId: 'console-lead', seen: true },
  ], components: [
    { id: 'collection-filter', name: 'Collection filter', real: true, hasDemo: true, sourcePath: 'src/sample/CollectionFilter.tsx', screenIds: ['collection'], note: 'Invented source reference.' },
    { id: 'reading-card', name: 'Reading card', real: false, hasDemo: false, screenIds: ['reader'], note: 'Draft component.' },
  ], fields: [FieldMatch.MATCHES, FieldMatch.DIFFERS, FieldMatch.NEW, FieldMatch.UNCHECKED].map((match, i) => ({ entity: 'reading', name: ['title', 'shelf', 'progress', 'summary'][i], match, sample: ['The Quiet Orchard', 'Later', '25%', 'A walk through the seasons'][i], screenIds: ['collection'], note: 'Invented field sample.' })), comments: [
    { id: 'design-question', at, text: 'Keep the reading workspace calm.' },
    { id: 'design-reply', at, text: 'The screens now share a quiet palette.', agentId: 'console-lead', replyTo: 'design-question' },
  ],
  uses: [{ screenId: 'collection', projectIds: ['console', 'rules'] }] };
  if (state.endsWith('-empty')) { record.screens = []; record.changes = []; record.components = []; record.fields = []; record.comments = []; }
  if (state === 'design-screens-approved') { record.approvedAt = at; record.screens = screens.map(s => ({ ...s, status: MockStatus.APPROVED })); }
  server.set(MockupService.method.watchMockups, [record]);
  server.set(MockupService.method.watchDesignFile, [{ exists: true, path: 'design/sample.pen', commit: 'a'.repeat(40), modifiedAt: at,
    flows: [{ screen: 'Collection', state: 'Empty', path: 'design/sample-collection.html' }], components: [], values: [] }]);
  server.answer(UsageService.method.getUsage, () => ({}));
  server.answer(FileService.method.repositorySetup, () => ({ state: 'ready', mainCheckout: true, summary: 'Invented checkout ready.', commit: 'a'.repeat(40), inventory: { head: 'a'.repeat(40), branch: 'master', setupRead: RepositorySetupRead.VALID, summary: 'Invented checkout ready.' } }));
  const source = new TextEncoder().encode('// Invented source for the collection filter demo.\nexport function CollectionFilter() { return <button>All books</button>; }\n');
  server.answer(FileService.method.listCheckouts, () => ({ checkouts: [{ ref: { place: { case: 'folderId', value: 'sample-design-checkout' } }, label: 'Sample design checkout', kind: CheckoutKind.PROJECT, projectId: 'console', branch: 'sample-design', runnerId: 'studio', runnerName: 'Sample machine', online: true, readOnly: true }] }));
  server.answer(FileService.method.listFolder, r => ({ entries: [{ name: r.path === 'src/sample' ? 'CollectionFilter.tsx' : r.path === 'src' ? 'sample' : 'src', kind: r.path === 'src/sample' ? FileEntryKind.FILE : FileEntryKind.FOLDER }] }));
  server.answer(FileService.method.readFile, () => ({ details: { size: BigInt(source.length), kind: FileKind.TEXT, mediaType: 'text/plain', readOnly: true }, data: source }));
  const publish = () => server.save(MockupService.method.watchMockups, record);
  server.answer(MockupService.method.markMockChangesSeen, r => { record.changes.forEach((c: any) => { if (r.changeIds.includes(c.id)) c.seen = true; }); publish(); return {}; });
  server.answer(MockupService.method.sendMockFeedback, r => {
    if (state === 'design-screen-comment-refused') throw new ConnectError('The sample comment was refused. Please try again.', Code.PermissionDenied);
    const list = r.screenId ? screens.find(s => s.id === r.screenId)!.comments : record.comments;
    list.push({ id: 'sample-comment-' + list.length, at, text: r.text } as any); publish(); return {};
  });
  server.answer(MockupService.method.approveScreen, r => { screens.find(s => s.id === r.screenId)!.status = MockStatus.APPROVED; publish(); return {}; });
  server.answer(MockupService.method.approveDesign, () => { record.approvedAt = at; record.screens.forEach((s: any) => s.status = MockStatus.APPROVED); publish(); return {}; });
  function frame(name: string, revision: number, empty = false, editor = false, component = false, screenName = 'Collection') {
    const title = editor ? 'OpenPencil editor service stand-in' : component ? 'Collection filter component demo' : screenName;
    const header = component ? `Filter demo · r${revision}` : `ORCHARD · ${screenName} · Invented sample · Revision ${revision}`;
    const compact = component ? 'body{font-size:12px;line-height:16px}header{padding:5px 8px;font-size:11px;white-space:nowrap}main{padding:8px}h1,small{display:none}nav{display:grid;grid-template-columns:1fr 1fr;gap:4px}button{padding:5px 2px;font:inherit;white-space:nowrap}p{margin:8px 0;line-height:16px}' : '';
    const books = '<article><small>READING NOW</small><h2>The Quiet Orchard</h2><p>A walk through the seasons.</p><progress value="25" max="100"></progress></article>';
    const content = editor
      ? '<p>This self-contained sample stands in for the OpenPencil editor service.</p><label>Canvas title <input value="Collection"></label><article contenteditable="true">Edit this invented canvas title.</article>'
      : screenName === 'Preferences' && !component
        ? '<article><h2>Reading preferences</h2><p><label><input type="checkbox" checked> Show reading progress</label></p><label>Text size <select><option>Regular</option><option>Large</option></select></label></article>'
        : screenName === 'Reader' && !component
          ? books + `<p>Chapter one · A quiet morning in the orchard.</p><button onclick="this.textContent='Page 2'">Next page</button>`
          : `<nav><button onclick="this.textContent=this.textContent==='All books'?'Reading now':'All books'">${revision === 1 ? 'Filter' : 'All books'}</button><button onclick="document.getElementById('notice').textContent='${component ? 'Book added.' : 'A sample book was added.'}'">Add a book</button></nav><p id="notice" aria-live="polite">${empty ? 'Your collection is empty. Add your first book.' : component ? '3 sample books.' : 'Three books for a quiet afternoon.'}</p>${empty || component ? '' : books + '<article><h2>Lanterns at Dusk</h2><p>Saved for later · Fiction</p></article>'}`;
    const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${title}</title><style>body{margin:0;background:#f7f4ec;color:#253b35;font:16px system-ui}header{padding:24px;background:#253b35;color:white}main{padding:32px;max-width:920px;margin:auto}article{padding:24px;background:white;border:1px solid #c9d1c9;border-radius:12px;margin:16px 0}button{padding:12px;border:1px solid #536a60;border-radius:6px;background:#e4eddf;color:#253b35;cursor:pointer}small{color:#68756a}h1{font-size:32px}nav{display:flex;gap:12px;flex-wrap:wrap}${compact}</style><header>${header}</header><main><small>Reading workspace</small><h1>${title}</h1>${content}</main></html>`;
    return { frame: { id: name, url: sampleFrame(name, html) } };
  }
  server.answer(MockupService.method.openMockFrame, r => {
    if (state === 'design-screen-frame-error') throw new ConnectError('The sample frame is unavailable.', Code.FailedPrecondition);
    const screen = screens.find(screen => screen.id === r.screenId);
    if (r.screenId && !screen) throw new ConnectError('Unknown sample screen.', Code.NotFound);
    const revision = r.rev ?? screen?.rev ?? record.revision;
    return frame([r.screenId || r.componentId, revision, r.state || 'default'].join('-'), revision, r.state === 'Empty', false, !!r.componentId, screen?.name);
  });
  server.answer(MockupService.method.openDesignEditor, () => frame('sample-editor', record.revision, false, true));
  server.answer(MockupService.method.openDesignFlowFrame, () => frame('recorded-flow', screens[0]!.rev, true));
  server.answer(MockupService.method.releaseMockFrame, () => ({}));
  if (state === 'design-screens-loading' || state === 'design-screens-error') server.use(router => {
    router.rpc(MockupService.method.watchMockups, async function* (_, { signal }) {
      if (state.endsWith('-error')) throw new ConnectError('The sample design could not be loaded.', Code.Unavailable);
      await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
    });
    return [MockupService.method.watchMockups];
  });
  return server;
}
