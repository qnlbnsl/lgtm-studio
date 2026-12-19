// The choices of an exported file. A page chooses whether its flows, notes, recent work and health go in. A JSON
// file holds the flows, the notes and the findings in any case, and chooses only the recent work: the tasks that
// explain the changes. A part that the graph has no data for cannot be chosen, and the server leaves it out in any case.
import { useState } from 'preact/hooks';
import { ArchitectureCorrectionKind, type ArchitectureExportContents, type ArchitectureGraph } from '@lgtm/api/architecture';
import { t, type TextKey } from '../../texts';
import { Dialog } from '../../ui';

type Part = 'flows' | 'notes' | 'recentWork' | 'health';
/** The file that the dialog exports: a page for any browser, or the JSON file. */
export type ExportKind = 'page' | 'json';
const PARTS: Record<ExportKind, Part[]> = { page: ['flows', 'notes', 'recentWork', 'health'], json: ['recentWork'] };
const WORDS = {
  page: { title: 'architecture.export.page_title', parts: 'architecture.export.page_parts', action: 'architecture.export.page_action' },
  json: { title: 'architecture.export.json_title', parts: 'architecture.export.json_parts', action: 'architecture.export.json_action' },
} as const satisfies Record<ExportKind, Record<string, TextKey>>;
const LABELS: Record<Part, TextKey & `architecture.export.page_${string}`> = {
  flows: 'architecture.export.page_flows', notes: 'architecture.export.page_notes', recentWork: 'architecture.export.page_recent', health: 'architecture.export.page_health',
};

/** The parts of a graph that hold anything to export. */
export function availableParts(graph: ArchitectureGraph | undefined): Record<Part, boolean> {
  return {
    flows: !!graph && (graph.flows.length > 0 || graph.screens.some((screen) => (screen.walkthrough?.steps.length ?? 0) > 0)),
    notes: !!graph && graph.corrections.some((c) => c.applied && c.kind === ArchitectureCorrectionKind.NOTE),
    recentWork: !!graph && graph.recentChanges.length > 0,
    health: !!graph && graph.findings.some((f) => !f.dismissed),
  };
}

export function ExportPageDialog({ kind = 'page', graph, busy, onExport, onClose }: {
  kind?: ExportKind; graph: ArchitectureGraph | undefined; busy: boolean;
  onExport: (contents: Pick<ArchitectureExportContents, Part>) => void; onClose: () => void;
}) {
  const available = availableParts(graph);
  const [chosen, setChosen] = useState<Record<Part, boolean>>(available);
  const offered = (part: Part) => PARTS[kind].includes(part) && chosen[part] && available[part];
  const words = WORDS[kind];
  return <Dialog title={t(words.title)} size="narrow" onClose={onClose}
    onSubmit={() => onExport({ flows: offered('flows'), notes: offered('notes'), recentWork: offered('recentWork'), health: offered('health') })}
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{t('architecture.export.page_cancel')}</button>
      <button type="submit" class="btn primary" disabled={busy} aria-busy={busy}>{t(words.action)}</button>
    </>}>
    <fieldset class="col arch-export-parts">
      <legend>{t(words.parts)}</legend>
      {PARTS[kind].map((part) => <label class="check" key={part}>
        <input type="checkbox" name={part} checked={chosen[part] && available[part]} disabled={!available[part]}
          onChange={(e) => { const on = e.currentTarget.checked; setChosen((was) => ({ ...was, [part]: on })); }} />
        {t(LABELS[part])}
      </label>)}
    </fieldset>
  </Dialog>;
}
