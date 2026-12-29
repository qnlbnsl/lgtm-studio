import { sampleFrame } from '../host/runtime';
import { workspace } from './shared';
import { MockupService, DesignGroup } from '@lgtm/api/mockups';
import { PreviewService, PreviewState } from '@lgtm/api/preview';
import { ProjectService } from '@lgtm/api/projects';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { SignInService, SignInMachineState } from '@lgtm/api/signins';
import { UsageService } from '@lgtm/api/usage';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';

// A whole invented page, bundled into each document. No remote resources.
function documentSample(editor = false, empty = false) {
  return `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Orchard collection</title><style>body{margin:0;background:#f5f2e9;color:#263e36;font:16px system-ui}header{background:#263e36;color:white;padding:24px}main{max-width:850px;margin:auto;padding:28px}article{background:white;padding:24px;border:1px solid #c8cec2;border-radius:12px;margin:18px 0}button,input{padding:12px;border:1px solid #64796b;border-radius:6px}button{cursor:pointer;background:#e3edda}h1{font-size:32px}</style><header>ORCHARD · Invented sample</header><main><h1>${editor ? 'OpenPencil editor service stand-in' : 'Your reading collection'}</h1>${editor ? '<p>This editable sample stands in for the OpenPencil editor service.</p><label>Canvas title <input value="Reading collection"></label><article contenteditable="true">Edit this invented canvas.</article>' : empty ? '<p>A quiet place for your next chapter.</p><p>No books in your collection.</p><button onclick="document.getElementById(\'notice\').textContent=\'A sample book was added.\'">Add a book</button><p id="notice" aria-live="polite"></p>' : '<p>A quiet place for your next chapter.</p><button onclick="this.textContent=this.textContent===\'All books\'?\'Reading now\':\'All books\'">All books</button> <button onclick="document.getElementById(\'notice\').textContent=\'A sample book was added.\'">Add a book</button><p id="notice" aria-live="polite">Two books in your collection.</p><article><h2>The Quiet Orchard</h2><p>Reading now · A walk through the seasons</p><progress max="100" value="25"></progress></article><article><h2>Lanterns at Dusk</h2><p>Saved for later · Fiction</p></article>'}</main></html>`;
}
export function designProduct(state: string) {
  const server = workspace();
  (server as any).services.push(MockupService, PreviewService);
  server.set(ProjectService.method.watchRepositories, [{ id: 'orchard', name: 'Orchard', letters: 'OR', mainBranch: 'main', tracked: true, folders: [{ id: 'orchard-folder', runnerId: 'studio', resolvedPath: '/sample/orchard' }] }]);
  server.set(ProjectService.method.watchProjects, server.list<any>(ProjectService.method.watchProjects).filter(p => p.id === 'console').map(p => ({ ...p, name: 'Reading workspace', repositoryId: 'orchard', folderId: 'orchard-folder' })));
  server.set(SignInService.method.watchSignIns, server.list<any>(SignInService.method.watchSignIns).map(row => ({ ...row, machines: row.machines.map((m: any) => ({ ...m, state: SignInMachineState.WORKS, preferred: true, description: { signedIn: true }, checkedAt: timestampFromMs(Date.now()) })) })));
  server.answer(UsageService.method.getUsage, () => ({}));
  server.answer(FileService.method.repositorySetup, () => ({ state: 'ready', mainCheckout: true, summary: 'Invented checkout ready.', commit: 'a'.repeat(40), inventory: { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Invented checkout ready.' } }));
  server.set(MockupService.method.watchMockups, [{ revision: 1 }]);
  const file = { exists: state !== 'design-file-no-file', path: state === 'design-file-no-file' ? '' : 'design/orchard.fig', commit: state === 'design-file-no-file' ? '' : 'a'.repeat(40), modifiedAt: state === 'design-file-no-file' ? undefined : timestampFromMs(Date.now() - 3600000), uncommitted: state === 'design-file-warnings', missingFontFamilies: state === 'design-file-warnings' ? ['Orchard Serif'] : [], sourcePaths: ['src/sample/Collection.tsx'], flows: [{ screen: 'Collection', state: 'Reading', path: 'design/collection.html' }, { screen: 'Collection', state: 'Empty', path: 'design/collection-empty.html' }], components: [{ name: 'Collection filter', group: 'Controls', rows: ['Small', 'Large'], columns: ['Default', 'Selected'], property: 'State', demoPath: 'design/filter.html' }], values: [{ group: DesignGroup.PALETTE, name: 'Forest', designValue: '#263e36', websiteValue: '#263e36' }, { group: DesignGroup.PALETTE, name: 'Paper', designValue: '#f5f2e9', websiteValue: '#f5f2e9' }, { group: DesignGroup.SPACE, name: 'Inset', designValue: '24px', websiteValue: '24px' }] };
  if (state === 'design-file-no-file') { file.flows = []; file.components = []; file.values = []; file.sourcePaths = []; }
  server.set(MockupService.method.watchDesignFile, [file]);
  server.answer(MockupService.method.createDesignFile, () => { file.exists = true; file.path = 'design/orchard.fig'; file.commit = 'a'.repeat(40); file.modifiedAt = timestampFromMs(Date.now()); server.save(MockupService.method.watchDesignFile, file); return {}; });
  const frame = (name: string, editor = false, empty = false) => ({ frame: { id: name, url: sampleFrame(name, documentSample(editor, empty)) } });
  server.answer(MockupService.method.openDesignFlowFrame, r => frame(r.path === 'design/collection-empty.html' ? 'orchard-flow-empty' : 'orchard-flow', false, r.path === 'design/collection-empty.html'));
  server.answer(MockupService.method.openDesignEditor, () => frame('orchard-editor', true));
  server.answer(MockupService.method.openMockFrame, () => frame('orchard-component'));
  server.answer(MockupService.method.releaseMockFrame, () => ({}));
  const preview = { id: 'orchard-preview', repositoryId: 'orchard', name: 'Orchard site', command: state === 'design-previews-shared-site' ? '' : 'pnpm dev', port: 5173, runnerId: 'studio', runnerName: 'Sample machine', branch: 'main', useRunningSite: state === 'design-previews-shared-site', state: state === 'design-previews-starting' ? PreviewState.STARTING : state === 'design-previews-stopped' ? PreviewState.STOPPED : state === 'design-previews-failed' ? PreviewState.FAILED : PreviewState.RUNNING, error: state === 'design-previews-failed' ? 'The invented sample could not bind its port.' : '' };
  server.set(PreviewService.method.watchPreviews, state === 'design-previews-empty' ? [] : [preview]);
  server.answer(PreviewService.method.startPreview, () => { preview.state = PreviewState.STARTING; preview.error = ''; server.save(PreviewService.method.watchPreviews, preview); setTimeout(() => { preview.state = PreviewState.RUNNING; server.save(PreviewService.method.watchPreviews, preview); }, 700); return {}; });
  server.answer(PreviewService.method.stopPreview, () => { preview.state = PreviewState.STOPPED; server.save(PreviewService.method.watchPreviews, preview); return {}; });
  let serial = 0;
  server.answer(PreviewService.method.openPreview, r => ({ frame: { id: r.frameId || 'orchard-preview-' + ++serial, url: 'data:text/html;charset=utf-8,' + encodeURIComponent(documentSample()), expiresAt: timestampFromMs(Date.now() + 600000) } }));
  server.answer(PreviewService.method.releasePreview, () => ({}));
  for (const [prefix, method] of [['design-file', MockupService.method.watchDesignFile], ['design-previews', PreviewService.method.watchPreviews]] as const) {
    if (state === prefix + '-loading' || state === prefix + '-error') server.use(router => {
      router.rpc(method as any, async function* (_: any, { signal }: any) {
        if (state.endsWith('-error')) throw new ConnectError('The invented sample records could not be loaded.', Code.Unavailable);
        await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
      }); return [method];
    });
  }
  return server;
}
