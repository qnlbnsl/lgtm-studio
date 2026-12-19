// The choices of an exported page: whether its flows, notes, recent work and health go in. A part that the
// graph has no data for cannot be chosen, and the server leaves it out in any case.
import { useState } from 'preact/hooks';
import { ArchitectureCorrectionKind, type ArchitectureExportContents, type ArchitectureGraph } from '@lgtm/api/architecture';
import { t, type TextKey } from '../../texts';
import { Dialog } from '../../ui';

type Part = 'flows' | 'notes' | 'recentWork' | 'health';
const PARTS: Part[] = ['flows', 'notes', 'recentWork', 'health'];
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

export function ExportPageDialog({ graph, busy, onExport, onClose }: {
  graph: ArchitectureGraph | undefined; busy: boolean;
  onExport: (contents: Pick<ArchitectureExportContents, Part>) => void; onClose: () => void;
}) {
  const available = availableParts(graph);
  const [chosen, setChosen] = useState<Record<Part, boolean>>(available);
  return <Dialog title={t('architecture.export.page_title')} size="narrow" onClose={onClose}
    onSubmit={() => onExport({ flows: chosen.flows && available.flows, notes: chosen.notes && available.notes, recentWork: chosen.recentWork && available.recentWork, health: chosen.health && available.health })}
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{t('architecture.export.page_cancel')}</button>
      <button type="submit" class="btn primary" disabled={busy} aria-busy={busy}>{t('architecture.export.page_action')}</button>
    </>}>
    <fieldset class="col arch-export-parts">
      <legend>{t('architecture.export.page_parts')}</legend>
      {PARTS.map((part) => <label class="check" key={part}>
        <input type="checkbox" name={part} checked={chosen[part] && available[part]} disabled={!available[part]}
          onChange={(e) => { const on = e.currentTarget.checked; setChosen((was) => ({ ...was, [part]: on })); }} />
        {t(LABELS[part])}
      </label>)}
    </fieldset>
  </Dialog>;
}
