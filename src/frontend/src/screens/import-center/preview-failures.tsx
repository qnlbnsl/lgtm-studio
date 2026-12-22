import { PreviewService, type ImportPreviewFailure } from '@lgtm/api/preview';
import { useEffect, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { offers } from '../../server/api';
import { captureSession, watchPreviews } from '../../server/sync';
import { t } from '../../texts';

// A preview can fail during Define, before there is a progress row or even a sprint.
export function usePreviewFailures(projectId: string | undefined): ImportPreviewFailure[] {
  const session = captureSession();
  const [status, setStatus] = useState<{ projectId: string; session: typeof session; failures: ImportPreviewFailure[] }>();
  useEffect(() => {
    if (!projectId || !session || !offers(PreviewService.typeName)) return;
    return watchPreviews(projectId, list => {
      if (session.isCurrent()) setStatus({ projectId, session, failures: list.flatMap(p => p.importFailure ?? []) });
    }, () => { /* The watch reconnects. Keep the last confirmed reason until it does. */ });
  }, [projectId, session]);
  return status && status.session === session && status.projectId === projectId ? status.failures : [];
}

export function PreviewFailures({ failures }: { failures: ImportPreviewFailure[] }) {
  if (!failures.length) return null;
  return <div class="ic-preview-failures" role="status">
    <Icon name="triangle-alert" size={16} />
    <div>
      <strong>{t('import_center.progress.part.interface')} · {t('import_center.progress.state.blocked')}</strong>
      {failures.map(f => <div key={f.previewId} data-preview-reason={f.reason}>{f.sentence}</div>)}
    </div>
  </div>;
}
