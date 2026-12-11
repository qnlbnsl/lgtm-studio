import { timestampMs } from '@bufbuild/protobuf/wkt';
import { savedAgo } from './shared';
import { Empty } from '../../ui';
import { t } from '../../texts';
import type * as wf from '../../server/workflows';
export function History({ opened, restore, readOnly, pending }: { opened: wf.GetWorkflowDefinitionResponse; restore: (version: number) => void; readOnly: boolean; pending: boolean }) {
  return <div class="wfb-history">{readOnly ? <Empty title={t('workflows.history.shipped')} /> : <table class="table" data-main aria-label={t('workflows.editor.history')}><thead><tr><th>{t('workflows.list.version')}</th><th>{t('workflows.list.saved')}</th><th><span class="sr">{t('workflows.common.actions')}</span></th></tr></thead><tbody>{[...opened.versions].sort((a, b) => b.version - a.version).map((v) => <tr key={v.version}><td>{t('workflows.history.version', { version: v.version })}{v.version === opened.version && <span class="wfb-first">{t('workflows.history.current')}</span>}</td><td title={v.savedAt ? new Date(timestampMs(v.savedAt)).toLocaleString() : undefined}>{v.savedAt ? savedAgo(timestampMs(v.savedAt)) : '—'}</td><td>{v.version !== opened.version && <button type="button" class="btn" disabled={pending} onClick={() => restore(v.version)}>{t('workflows.history.open')}</button>}</td></tr>)}</tbody></table>}</div>;
}
