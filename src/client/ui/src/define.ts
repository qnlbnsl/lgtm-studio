// The Define record of a project: the draft of the end result, the questions that decide
// it, and what the owner agreed. The Project view reads it beside the lead's conversation.
//
// The sample is the Define conversation of the project "We're trying issue 940", which ran
// on 2026-11-19. The owner's and the lead's words are theirs. The lead's two proposal cards
// are recut here: the proposal sits in the draft, and each decision is its own question.
import { store } from './lib';
import type { Project, State } from './types';
import { inDefine, stageLoaded, workOffered } from './server/work-records';

// ---- the record --------------------------------------------------------------------





// ---- the sample --------------------------------------------------------------------

// ---- reading -----------------------------------------------------------------------
// Every project opens on its Project view, decided by the owner on 2026-11-20. The live
// website keeps opening the board until the Project view is wired to the engine.
// Callers pass the state and the project. The choice does not depend on them yet.
// A project opens on its command center, decided by the owner on 2026-11-23. One that is still being
// defined has nothing to report yet, so it opens on its end result. The live website opens the board.
// A project of the server is in Define until its stage says otherwise; the sample and the live website read the project's stage.
const definedYet = (s: State | undefined, p: Project | undefined): boolean =>
  !p || (!inDefine(p.id));
// While no screen holds a server project's stage, its address names no view: the project's page reads the stage and
// then opens the view that fits it.
export function homeTab(s?: State, p?: Project): string {
  if (p?.kind === 'import') return 'center';
  const state = s ?? store.state;
  if (p && workOffered() && !stageLoaded(p.id)) return '';
  return definedYet(state, p) ? 'center' : 'end-result';
}

// ---- what the owner does -------------------------------------------------------------
// The message box on the Project view speaks about one statement when the owner chose one.
// Anything else is an ordinary message.
// Agreeing to the end result ends Define. The project moves to Design when screens change,
// and to Plan when they do not. `startDesign` starts the Design team in the first case.
