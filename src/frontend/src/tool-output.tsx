import { useEffect, useState } from 'preact/hooks';
import { ToolKind, type GetToolOutputResponse, type ThreadTool } from '@lgtm/api/agents';
import type { LeadThread } from './server/agent-thread';
import { t } from './texts';
import { Dialog } from './ui';

const kindLabels: Partial<Record<ToolKind, string>> = {
  [ToolKind.READ]: t('thread.tool_kind.read'),
  [ToolKind.EDIT]: t('thread.tool_kind.edit'),
  [ToolKind.DELETE]: t('thread.tool_kind.delete'),
  [ToolKind.MOVE]: t('thread.tool_kind.move'),
  [ToolKind.SEARCH]: t('thread.tool_kind.search'),
  [ToolKind.EXECUTE]: t('thread.tool_kind.execute'),
  [ToolKind.THINK]: t('thread.tool_kind.think'),
  [ToolKind.FETCH]: t('thread.tool_kind.fetch'),
  [ToolKind.OTHER]: t('thread.tool_kind.other'),
};

export const toolKindLabel = (kind: ToolKind): string | undefined => kindLabels[kind];

/**
 * Whether the action that opens the whole output is offered. The preview can start with a place line, such as the
 * command or the path, which is not part of the output, so its length says nothing about how much of the output it
 * shows. Any stored or cut output is therefore offered.
 */
export function hasWholeToolOutput(tool: ThreadTool): boolean {
  return tool.outputCut || tool.outputBytes > 0n;
}

export function ToolOutput({ thread, item, title, onClose }: {
  thread: LeadThread; item: bigint; title: string; onClose: () => void;
}) {
  const [output, setOutput] = useState<GetToolOutputResponse | 'failed'>();
  useEffect(() => {
    const controller = new AbortController();
    void thread.getToolOutput(item, controller.signal).then((reply) => {
      if (!controller.signal.aborted) setOutput(reply);
    }, () => {
      if (!controller.signal.aborted) setOutput('failed');
    });
    return () => controller.abort();
  }, [thread, item]);

  return <Dialog title={t('thread.tool_output.title')} size="wide" onClose={onClose}>
    <div class="muted" style="overflow-wrap:anywhere">{title}</div>
    {output === 'failed' ? <div role="alert">{t('thread.tool_output.failed')}</div>
      : output === undefined ? <div role="status">{t('thread.tool_output.loading')}</div>
        : <>
          {output.cut && <div class="muted">{t('thread.tool_output.cut')}</div>}
          <pre class="code" tabIndex={0} style="margin:0;min-width:0;white-space:pre;overflow:auto">{output.text}</pre>
        </>}
  </Dialog>;
}
