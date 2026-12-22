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

const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ';
function letters(number: number): string {
  let result = '';
  while (number > 0) {
    number--;
    result = alphabet[number % 26] + result;
    number = Math.floor(number / 26);
  }
  return result;
}

/** Makes the assignments used by the sample's simulated writes. */
export function createSampleIdentifiers() {
  const repositories = Object.values(sampleRepositories);
  const reserved = new Set(repositories.map((repo) => repo.letters));
  const counts = new Map(repositories.map((repo) => [
    repo.letters, Object.values(sampleProjects).filter((project) => project.repositoryId === repo.id).length,
  ]));

  function trackRepository(name: string): string {
    const [first, second] = name.toUpperCase().match(/[A-Z0-9]+/g) ?? [];
    const left = first?.[0] ?? 'X';
    const initial = left + (second?.[0] ?? first?.[1] ?? 'X');
    const candidates = [initial, ...Array.from(alphabet, (b) => left + b)];
    for (const a of alphabet) for (const b of alphabet) candidates.push(a + b);
    let assigned = candidates.find((candidate) => !reserved.has(candidate));
    let suffix = 1;
    while (assigned === undefined) {
      const candidate = initial + letters(suffix++);
      if (!reserved.has(candidate)) assigned = candidate;
    }
    reserved.add(assigned);
    return assigned;
  }

  function createProject(repositoryLetters: string): string {
    const number = counts.get(repositoryLetters) ?? 0;
    counts.set(repositoryLetters, number + 1);
    return letters(Math.floor(number / 99) + 1) + String(number % 99 + 1).padStart(2, '0');
  }

  return { trackRepository, createProject };
}

/** Assigns the next label in the sample's shared sprint and task numbering. */
export function sampleTaskLabel(repositoryLetters: string, projectCode: string, labels: readonly string[]): string {
  const last = labels.reduce((n, label) => Math.max(n, Number(label.split('-').at(-1)) || 0), 0);
  return `${repositoryLetters}-${projectCode}-${last + 1}`;
}
