import { go, update } from './lib';
import { setPref } from './actions';

/** The phone shows one pane at a time. The desktop can have its conversation hidden. */
export function openRepositoryChat(repositoryId: string): void {
  update((s) => { s.ui.mcPane = 'talk'; });
  setPref('panelOpen', true);
  go('/r/' + repositoryId);
}
