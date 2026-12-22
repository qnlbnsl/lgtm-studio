// A new sample import runs independently of the open tab. Its products use the paths in extras-sample.ts.
import { create } from '@bufbuild/protobuf';
import { ArchitectureBoardSchema, ArchitectureItemKind as Kind } from '@lgtm/api/architecture';
import type { Project, State } from '../../types';

export const sampleFiles = 1380;
export const sampleProducts = [
  { id: 'web', label: 'Web app', primary: true, paths: ['apps/web', 'packages/ui', 'packages/sdk'] },
  { id: 'server', label: 'Server', primary: true, paths: ['services/api', 'packages/sdk'] },
];

export function sampleProductsBoard(paths: readonly string[], jobId: string) {
  const tops = [...new Set(paths.map(path => path.split('/')[0]!))];
  const cards = tops.map(path => ({ id: path, kind: Kind.AREA, label: path, path }));
  if (jobId === 'job-import-atlas') {
    cards.push({ id: 'archive', kind: Kind.FOLDER, label: 'Archive', path: 'docs/archive' });
  }
  return create(ArchitectureBoardSchema, { graphId: 'sample', cards, pages: 1 });
}

export function sampleAssignments(id: string): Project['importDiscovery'] {
  return ['products', 'dependencies', 'interface', 'tests', 'architecture'].map(part => ({
    part, state: 'working', workerId: '', detail: '', jobId: part === 'architecture' ? 'sample-' + id : '',
  }));
}

export function finishSampleDiscovery(s: State, id: string) {
  const project = s.projects.find(p => p.id === id);
  const lead = s.agents.find(a => a.id === project?.lead);
  if (s.server.agentMode || !project?.importDiscovery || project.archived || lead?.state !== 'working') return;
  for (const part of project.importDiscovery) part.state = part.part === 'architecture' ? 'mapped' : 'reported';
  lead.state = 'waiting';
  lead.workState = 'waiting';
  lead.activity = 'Waiting on 1 request';
  s.requests.push({
    id: id + '-products', kind: 'question', agent: lead.id, project: id, importChoice: 'products',
    title: 'Products available for import', body: 'The scouts found two products.', multi: true,
    createdAt: Date.now(), status: 'open', options: sampleProducts,
  });
}
