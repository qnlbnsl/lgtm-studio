// A page that shows Project Settings of a project from a server (stage 1, part 2, item s1-perm-W3).
//
// It connects through the website's own discovery and watches, and draws the project's settings by the address
// after the #. The website's shell does not route the settings of a real project yet, so this page draws the
// screen that the shell will show there.
import '../../src/css/tokens.css';
import '../../src/css/base.css';
import '../../src/css/screens.css';
import { render } from 'preact';
import { byId, emptyState } from '../../src/data';
import { store, useRoute, useStore } from '../../src/lib';
import { RealProjectSettings } from '../../src/screens/service';
import { start } from '../../src/server/sync';
import { Toasts } from '../../src/ui';
import type { State } from '../../src/types';

// The website's shell seeds the page's own view state. This page starts it empty.
store.state = { ...emptyState(), ui: {}, workflow: {}, notifications: [] } as unknown as State;

function Shell() {
  const s = useStore();
  const route = useRoute();
  const [top, id, view] = route.parts;
  const project = top === 'p' ? byId(s.projects, id) : undefined;
  return <div class="app" style="height:100vh;display:flex;flex-direction:column">
    <main class="view-body" style="flex:1;min-height:0;overflow:auto">
      {project && view === 'settings' && <RealProjectSettings s={s} project={project} />}
    </main>
    <Toasts s={s} />
  </div>;
}

render(<Shell />, document.body);
start(() => {});
