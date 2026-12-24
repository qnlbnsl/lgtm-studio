// The Define record of a project: the draft of the end result, the questions that decide
// it, and what the owner agreed. The Project view reads it beside the lead's conversation.
import { store } from './lib';
import type { Project, State } from './types';
import { inDefine, projectStage, stageLoaded, workOffered } from './server/work-records';

// ---- the record --------------------------------------------------------------------
// ---- reading -----------------------------------------------------------------------
// A project opens on its command center, decided by the owner on 2026-11-23. One that is still being
// defined has nothing to report yet, so it opens on its end result.
// A project of the server is in Define until its stage says otherwise.
const definedYet = (s: State | undefined, p: Project | undefined): boolean =>
  !p || (!inDefine(p.id));
// While no screen holds a server project's stage, its address names no view: the project's page reads the stage and
// then opens the view that fits it.
export function homeTab(s?: State, p?: Project): string {
  if (p?.kind === 'import') return 'center';
  const state = s ?? store.state;
  if (p && workOffered() && !stageLoaded(p.id)) return '';
  // A workflow of steps has no phase of the project, so its project opens at the run.
  if (p && workOffered() && !projectStage(p.id)) return 'status';
  return definedYet(state, p) ? 'center' : 'end-result';
}

// ---- what the owner does -------------------------------------------------------------
// The message box on the Project view speaks about one statement when the owner chose one.
// Anything else is an ordinary message.
// Agreeing to the end result ends Define. The project moves to Design when screens change,
// and to Plan when they do not. `startDesign` starts the Design team in the first case.
