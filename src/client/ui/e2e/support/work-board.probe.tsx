// A page that shows the Board, a sprint's page and a repository's Board from a server.
//
// It connects through the website's own discovery and watches, and draws the screens of
// src/screens/project.tsx by the address after the #. The shell of the website routes these
// addresses in its own file, so this page stands in for that routing only.
import '../../src/css/tokens.css';
import '../../src/css/base.css';
import '../../src/css/screens.css';
import '../../src/css/center.css';
import { render } from 'preact';
import { byId, emptyState } from '../../src/data';
import { store, useRoute, useStore } from '../../src/lib';
import { ProjectCenter } from '../../src/screens/center';
import { Board, RepoBoard, SprintPage } from '../../src/screens/project';
import { start } from '../../src/server/sync';
import { Toasts } from '../../src/ui';
import type { State } from '../../src/types';

// The website's shell seeds the page's own view state. This page starts it empty.
store.state = { ...emptyState(), ui: {}, workflow: {}, notifications: [] } as unknown as State;

function Shell() {
  const s = useStore();
  const route = useRoute();
  const [top, id, view] = route.parts;
  let body = null;
  if (top === 'p') {
    const project = byId(s.projects, id);
    if (project && view === 'board') body = <Board s={s} project={project} route={route} />;
    else if (project && view === 'center') body = <ProjectCenter s={s} project={project} />;
    else if (project && view === 'sprint') body = <SprintPage s={s} project={project} sprintId={route.parts[3]!} tab={route.parts[4]} task={route.parts[5]} />;
  } else if (top === 'r') {
    const repo = byId(s.repos, id);
    if (repo) body = <RepoBoard s={s} repo={repo} route={route} />;
  }
  return <div class="app" style="height:100vh;display:flex;flex-direction:column">
    <main class="view-body" style="flex:1;min-height:0;display:flex;flex-direction:column">{body}</main>
    <Toasts s={s} />
  </div>;
}

render(<Shell />, document.body);
start(() => {});
