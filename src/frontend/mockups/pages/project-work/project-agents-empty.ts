// Title: project-agents — empty team
import { prepare } from '../../host/runtime';
import { RequestService } from '@lgtm/api/requests';
import { AgentService } from '@lgtm/api/agents';
prepare('light', '/p/console/agents');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/agents', server => {
  server.remove(RequestService.method.watchRequests, 'q-large');
  server.set(AgentService.method.watchAgents, server.list<any>(AgentService.method.watchAgents).filter(agent => agent.teamId !== 'console-threads'));
});
// The team feed must arrive before the menu items are created.
for (let attempt = 0; ; attempt++) {
  if ((window as any).lgtm.store.state.teams.some((team: any) => team.id === 'console-threads')) break;
  if (attempt === 299) throw new Error('The Threads team did not arrive.');
  await new Promise(resolve => setTimeout(resolve, 50));
}
(await control('button[aria-label="Filter by team"]')).click();
const items = await control('[role="menu"]');
const threads = Array.from(items.querySelectorAll<HTMLElement>('[role="menuitemradio"], [role="menuitemcheckbox"], [role="menuitem"]')).find(item => item.textContent?.includes('Threads'));
if (!threads) throw new Error('The Threads filter did not arrive.');
threads.click();
