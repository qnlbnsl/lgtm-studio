import { PreviewService, type ImportPreviewFailure } from '@lgtm/api/preview';
import { useEffect, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { offers } from '../../server/api';
import { captureSession, watchPreviews } from '../../server/sync';
import { t } from '../../texts';

// A preview can fail during Define, before there is a progress row or even a sprint.
export function PreviewFailures({ projectId }: { projectId: string }) {
  const session = captureSession();
  const [status, setStatus] = useState<{ session: typeof session; failures: ImportPreviewFailure[] }>();
  useEffect(() => {
    if (!session || !offers(PreviewService.typeName)) return;
    return watchPreviews(projectId, list => {
      if (session.isCurrent()) setStatus({ session, failures: list.flatMap(p => p.importFailure ?? []) });
    }, () => { /* The watch reconnects. Keep the last confirmed reason until it does. */ });
  }, [projectId, session]);
  if (!status || status.session !== session || !status.failures.length) return null;
  return <div class="ic-preview-failures" role="status">
    <Icon name="triangle-alert" size={16} />
    <div>
      <strong>{t('import_center.progress.part.interface')} · {t('import_center.progress.state.blocked')}</strong>
      {status.failures.map(f => <div key={f.previewId} data-preview-reason={f.reason}>{f.sentence}</div>)}
    </div>
  </div>;
}
