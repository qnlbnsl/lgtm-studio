// The time estimates of the import wizard, for sample mode. They follow src/server/internal/importscope/estimate.go
// (rates of 2026-12-20) with the same integer arithmetic. The cases in src/contracts/testdata/import-estimates.json are
// checked against both, so a change to a rate in one place fails a test in the other.
import { ImportComplexity, ImportPart } from '@lgtm/api/checkouts';

const scoreOf = (high: number): ImportComplexity =>
  high <= 10 ? ImportComplexity.TRIVIAL : high <= 30 ? ImportComplexity.SMALL : high <= 90 ? ImportComplexity.MODERATE : high <= 240 ? ImportComplexity.LARGE : ImportComplexity.VERY_LARGE;

const entry = (part: ImportPart, component: string, count: number, low: number, high: number) => {
  high = Math.max(high, low + 1);
  return { part, component, count, minutesLow: low, minutesHigh: high, complexity: scoreOf(high) };
};

export interface EstimateComponent { name: string; tests?: number; screens?: number; testsPartial?: boolean; screensPartial?: boolean }

/** The estimate of every part of an import from the counts of a scan. */
export function estimateImport(files: number, components: EstimateComponent[]) {
  const out = [
    entry(ImportPart.DISCOVERY, '', files, Math.max(1, Math.ceil(1.0 * files / 1000)), Math.max(2, Math.ceil(3.0 * files / 1000))),
    entry(ImportPart.GUIDE, '', 0, 60, 100),
    entry(ImportPart.WORKSPACE, '', 0, 5, 20),
  ];
  for (const c of components) {
    const n = c.tests ?? 0;
    if (n > 0 && !c.testsPartial) out.push(entry(ImportPart.TESTS, c.name, n, Math.max(1, Math.ceil(2.0 * n / 100)), Math.max(1, Math.ceil(5.0 * n / 100))));
  }
  for (const c of components) {
    const n = c.screens ?? 0;
    if (n > 0 && !c.screensPartial) out.push(entry(ImportPart.INTERFACE, c.name, n, n * 3, n * 8));
  }
  return out;
}

/** The agent step of the architecture analysis, in minutes. */
export function agentMinutes(files: number) {
  return { low: Math.min(5 + Math.floor(files / 1000), 15), high: Math.min(15 + Math.floor(files / 200), 60) };
}

/** Sample counts, components and estimates for a checkout of the given number of files. */
export function sampleImportScan(files: number) {
  const server = Math.round(files * 0.6), frontend = files - server;
  const components = [
    { name: 'src/server', files: server, tests: Math.round(server * 1.2), screens: 0 },
    { name: 'src/client/ui', files: frontend, tests: Math.round(frontend * 0.4), screens: Math.round(frontend / 12) },
  ];
  return {
    tests: components.reduce((sum, c) => sum + c.tests, 0), screenFiles: components.reduce((sum, c) => sum + c.screens, 0),
    components, estimates: estimateImport(files, components),
  };
}
