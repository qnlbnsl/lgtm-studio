// What an import waits for, when it waits for the owner. The header of the Import center, the project tree and the
// tab of the deliverables read it here, so they name the same thing and lead to the same place.
import { answerableRequests, importActive, importRetries, pendingProposals, proposalRoute, questionRoute, resultRoute } from '../../data';
import { projectStage } from '../../server/work-records';
import type { Project, State } from '../../types';

/** The owner approves the requirements: a confirmed draft that Extras do not approve, or requirements that were reopened. */
export function approvalWaits(project: Project): boolean {
  const stage = projectStage(project.id);
  return importActive(project) && !!stage?.endResult?.revision && !stage.endResult.agreed
    && (stage.phaseId !== 'define' || !!project.importScopeReady);
}

/** The deliverables can be read: the lead confirmed them, or the owner approved them before a later change took the confirmation back. */
export const deliverablesReady = (project: Project): boolean =>
  !!project.importScopeReady || !!projectStage(project.id)?.endResult?.agreed;

/** A delivery that works leaves its phase in the same write, so an import that is still in it needs the owner. */
const deliveryWaits = (project: Project) => importActive(project) && projectStage(project.id)?.phaseId === 'delivery';

/** How many decisions the page of the deliverables holds. One approval also saves the decisions about the proposals. */
export function deliverableDecisions(s: State, project: Project): number {
  const proposals = pendingProposals(s, project).length;
  return proposals + importRetries(s, project).length + (deliveryWaits(project) || !proposals && approvalWaits(project) ? 1 : 0);
}

export interface OwnerWait { for: 'answer' | 'approval' | 'decision'; to: string }

/** The first thing that the owner decides after the choices of the wizard. */
export function ownerWait(s: State, project: Project): OwnerWait | undefined {
  const requests = answerableRequests(s, { project: project.id });
  const question = requests.find(r => r.kind === 'question' && r.importChoice !== 'products');
  if (question) return { for: 'answer', to: questionRoute(question) };
  const approval = requests.find(r => r.kind === 'approval');
  if (approval) return { for: 'approval', to: questionRoute(approval) };
  const proposal = pendingProposals(s, project)[0];
  if (proposal !== undefined) return { for: 'decision', to: proposalRoute(project.id, proposal) };
  if (approvalWaits(project)) return { for: 'approval', to: resultRoute(project.id) };
  if (importRetries(s, project).length || deliveryWaits(project)) return { for: 'decision', to: resultRoute(project.id) };
  return undefined;
}
