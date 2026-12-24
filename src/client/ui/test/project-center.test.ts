import { create } from '@bufbuild/protobuf';
import { CommandCentersSchema } from '@lgtm/api/addons';
import { h, render } from 'preact';
import { expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { store } from '../src/lib';
import { ProjectCenter } from '../src/screens/center';
import * as addons from '../src/server/addons';
import type { Project, State } from '../src/types';

it('keeps a saved add-on in its slot across catalog changes and both project filter states', async () => {
  const root = document.createElement('div');
  const previous = store.state;
  const s = store.state = emptyState() as State;
  s.ui = {} as State['ui'];
  Object.assign(s.server, { repositoryMode: true, agentMode: true });
  const project = { id: 'one', name: 'One', repo: 'shop', lead: 'lead' } as Project;
  s.repos.push({ id: project.repo, name: 'Shop', prefix: 'SH', main: 'main', folders: {} });
  s.projects.push(project, { ...project, id: 'two', name: 'Two' }, { ...project, id: 'three', name: 'Elsewhere', repo: 'other' });
  s.prefs.projectCenter = [{ widget: 'board/projects', size: 'L', columns: 9, height: 260 }];
  const catalog = create(CommandCentersSchema, { widgets: [
    { key: 'board/projects', name: 'Roster', available: true, sizes: ['S', 'L'],
      view: { from: 'projects', large: { drawing: { case: 'list', value: { text: '{name}', limit: 10 } } } } },
  ] });
  const watch = vi.spyOn(addons, 'watchCommandCenters').mockReturnValue(catalog);
  const draw = () => render(h(ProjectCenter, { s, project }), root);
  try {
    for (const all of [undefined, project.id]) {
      s.ui.centerAll = all;
      catalog.widgets[0]!.available = false;
      draw();
      expect(root.querySelector('[aria-label=Roster]')).toBeNull();
      catalog.widgets[0]!.available = true;
      draw();
      const first = root.querySelector<HTMLElement>('.cc-grid > section')!;
      expect(first.getAttribute('aria-label')).toBe('Roster');
      expect(first.style.height).toBe('260px');
      expect(first.style.getPropertyValue('--cc-span')).toBe('9');
      expect([...first.querySelectorAll('.hc-list-text')].map(el => el.textContent)).toEqual(['One', 'Two']);
    }
  } finally {
    render(null, root);
    await vi.waitFor(() => expect(s.ui.ccEdit).toBe(false));
    watch.mockRestore();
    store.state = previous;
  }
});
