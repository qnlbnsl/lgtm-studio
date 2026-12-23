import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, type ImportExtraChoice, ProjectKind, type Project, type Repository } from '@lgtm/api/projects';

export const sampleRepositories = {
  lgtm: { id: 'lgtm', name: 'lgtm-studio', letters: 'LS', mainBranch: 'master' },
  'atlas-docs': { id: 'atlas-docs', name: 'atlas-docs', letters: 'AD', mainBranch: 'main' },
  'billing-api': { id: 'billing-api', name: 'billing-api', letters: 'BA', mainBranch: 'main' },
} satisfies Record<string, Pick<Repository, 'id' | 'name' | 'letters' | 'mainBranch'>>;

export const sampleProjects = {
  console: { id: 'console', repositoryId: 'lgtm', name: 'Agent console', code: 'A01' },
  rules: { id: 'rules', repositoryId: 'lgtm', name: 'Standing permission rules', code: 'A02' },
  phone: { id: 'phone', repositoryId: 'lgtm', name: 'Phone companion', code: 'A03' },
  apiref: { id: 'apiref', repositoryId: 'atlas-docs', name: 'API reference', code: 'A02' },
  exports: { id: 'exports', repositoryId: 'billing-api', name: 'Invoice exports', code: 'A01' },
  importbilling: { kind: ProjectKind.IMPORT, id: 'importbilling', repositoryId: 'billing-api', name: 'Import billing-api', code: 'A02' },
  importatlas: { kind: ProjectKind.IMPORT, id: 'importatlas', repositoryId: 'atlas-docs', name: 'Import atlas-docs', code: 'A03' },
  importlgtm: { kind: ProjectKind.IMPORT, id: 'importlgtm', repositoryId: 'lgtm', name: 'Import lgtm-studio', code: 'A04' },
  docsrefresh: { id: 'docsrefresh', repositoryId: 'atlas-docs', name: 'Docs refresh', code: 'A01', archived: true },
} satisfies Record<string, Pick<Project, 'id' | 'repositoryId' | 'name' | 'code'> & Partial<Pick<Project, 'archived' | 'kind'>>>;

// The editable example on the sample import's Extras step, before Finish.
export const sampleExtraChoices = [
  { component: 'apps/web', part: ImportPart.TESTS, timing: Timing.NOW },
  { component: 'apps/web', part: ImportPart.INTERFACE, timing: Timing.AS_YOU_GO },
  { component: 'services/api', part: ImportPart.TESTS, timing: Timing.NOW },
  { component: 'packages/ui', part: ImportPart.TESTS, timing: Timing.SKIP },
  { component: 'packages/ui', part: ImportPart.INTERFACE, timing: Timing.NOW },
  { component: 'packages/sdk', part: ImportPart.TESTS, timing: Timing.SKIP },
] satisfies Pick<ImportExtraChoice, 'component' | 'part' | 'timing'>[];
