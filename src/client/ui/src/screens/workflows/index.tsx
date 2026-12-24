import { NotConnected } from '../../ui';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { WorkflowList } from './list';
import { WorkflowEditor } from './editor';
import { ProfileEditor } from './profile';
import { placeOfRoute, placePath, type Tab } from './shared';
export function Workflows({ s, route }: { s: State; route: Route }) {
  if (!wf.workflowsOffered()) return <NotConnected what="Workflows" />;
  if (!route.parts[1]) return <WorkflowList s={s} />;
  const place = placeOfRoute(route.parts);
  if (place.kind === wf.DefinitionKind.AGENT) return <ProfileEditor key={placePath(place)} s={s} route={route} place={place} />;
  const wanted = route.parts[4];
  const tab: Tab = wanted === 'text' || wanted === 'phases' ? 'text' : wanted === 'agents' || wanted === 'steps' ? wanted : 'diagram';
  return <WorkflowEditor key={placePath(place)} s={s} route={route} place={place} tab={tab} />;
}
