// A page that shows "Repository setup" of a tracked repository from a server (stage 1, part 5, item s1-repo-W3).
//
// It connects through the website's own discovery and watches, and draws the page of the repository by the address
// after the #. The website's shell shows "not connected" for a repository without a folder on a server, so this page
// draws the screen that the shell will show there. An address of a repository that is not known shows "Gone".
import '../../src/css/tokens.css';
import '../../src/css/base.css';
import '../../src/css/screens.css';
import { render } from 'preact';
import { byId, emptyState } from '../../src/data';
import { store, useRoute, useStore } from '../../src/lib';
import { RepoSetup } from '../../src/screens/service';
import { start } from '../../src/server/sync';
import { DialogHost, Toasts } from '../../src/ui';
import type { State } from '../../src/types';

// The website's shell seeds the page's own view state. This page starts it empty.
store.state = { ...emptyState(), ui: {}, workflow: {}, notifications: [] } as unknown as State;

function Shell() {
  const s = useStore();
  const route = useRoute();
  const [top, id] = route.parts;
  const repo = top === 'r' ? byId(s.repos, id) : undefined;
  return <div class="app" style="height:100vh;display:flex;flex-direction:column">
    <main class="view-body" style="flex:1;min-height:0;overflow:auto">
      {repo ? <RepoSetup s={s} repo={repo} /> : s.server.synced && <p data-gone>Gone</p>}
    </main>
    <DialogHost s={s} />
    <Toasts s={s} />
  </div>;
}

render(<Shell />, document.body);
start(() => {});
