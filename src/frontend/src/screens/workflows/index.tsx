import { NotConnected } from '../../ui';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { WorkflowList } from './list';
import { WorkflowEditor } from './editor';
import { placePath, type Tab } from './shared';
export function Workflows({ s, route }: { s: State; route: Route }) {
  if (!wf.workflowsOffered()) return <NotConnected what="Workflows" />;
  if (!route.parts[1]) return <WorkflowList s={s} />;
  const repo = route.parts[1] === 'repo';
  const place: wf.WorkflowPlace = { scope: repo ? wf.WorkflowScope.REPOSITORY : route.parts[1] === 'server' ? wf.WorkflowScope.SERVICE : wf.WorkflowScope.SHIPPED, ...(repo ? { repositoryId: route.parts[2] ?? '' } : {}) };
  const wanted = route.parts[repo ? 3 : 2];
  const tab: Tab = wanted === 'map' || wanted === 'settings' || wanted === 'history' ? wanted : 'phases';
  return <WorkflowEditor key={placePath(place)} s={s} route={route} place={place} tab={tab} />;
}
