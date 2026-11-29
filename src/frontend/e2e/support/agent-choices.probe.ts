import { unmount } from '../../src/app';
import { store } from '../../src/lib';
import { realLeadChoiceOptions, resolveRealLeadChoice } from '../../src/project-lead';
import { currentChoices } from '../../src/server/agent-records';
import { captureSession } from '../../src/server/sync';

function scope() {
  const current = captureSession();
  if (!current) throw new Error('The standalone workspace has no current session.');
  return current;
}

const root = document.createElement('div');
root.id = 'app';
document.body.append(root);
await import('../../src/main');

const probe = {
  workspace() {
    const { server, settings, setupData } = store.state;
    return {
      ready: Boolean(server.agentMode && server.synced && captureSession()),
      hasSavedLead: Boolean(settings.projectLead || setupData?.lead),
    };
  },
  records() { return currentChoices(scope()); },
  options(machineId: string) { return realLeadChoiceOptions(scope(), machineId); },
  resolve(machineId: string, selection: Parameters<typeof resolveRealLeadChoice>[2]) {
    return resolveRealLeadChoice(scope(), machineId, selection);
  },
  stop() { unmount(root); },
};

declare global { interface Window { agentChoicesProbe: typeof probe } }
window.agentChoicesProbe = probe;
