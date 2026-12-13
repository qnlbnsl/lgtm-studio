import { useEffect, useState } from 'preact/hooks';
import { ToolKind, ToolStatus, type GetToolOutputResponse, type ThreadTool } from '@lgtm/api/agents';
import { agentOf, placePath, projectOf } from './data';
import { href, useStore } from './lib';
import type { LeadThread } from './server/agent-thread';
import { filePath, filesOffered } from './server/checkouts';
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

/** Reads the checkout path carried in the first line of a completed edit's preview. */
export function toolEditPath(tool: ThreadTool): string | undefined {
  if (tool.kind !== ToolKind.EDIT || tool.status !== ToolStatus.COMPLETED) return;
  const first = tool.preview.split('\n', 1)[0];
  if (!first?.startsWith('File: ')) return;
  const path = first.slice('File: '.length);
  if (/[\p{C}\p{Zl}\p{Zp}\\]/u.test(path) ||
      path.split('/').some((part) => !part || part === '.' || part === '..' || part.toLowerCase() === '.git')) return;
  return path;
}

export function ToolOutput({ thread, item, tool, agentId, onClose }: {
  thread: LeadThread; item: bigint; tool: ThreadTool; agentId: string; onClose: () => void;
}) {
  const [output, setOutput] = useState<GetToolOutputResponse | 'failed'>();
  // Read once on opening and again on a terminal update. The final result
  // follows the output pieces, so streaming never reloads the entire file.
  const terminal = tool.status === ToolStatus.COMPLETED || tool.status === ToolStatus.FAILED;
  const whole = hasWholeToolOutput(tool);
  const edit = toolEditPath(tool);
  const state = useStore();
  const agent = agentOf(state, agentId);
  const place = projectOf(state, agent?.project);
  useEffect(() => {
    if (!whole) return;
    const controller = new AbortController();
    void thread.getToolOutput(item, controller.signal).then((reply) => {
      if (!controller.signal.aborted) setOutput(reply);
    }, () => {
      if (!controller.signal.aborted) setOutput('failed');
    });
    return () => controller.abort();
  }, [thread, item, whole, terminal]);

  return <Dialog title={t(whole ? 'thread.tool_output.title' : 'thread.tool_output.edit')} size="wide" onClose={onClose}>
    <div class="muted" style="overflow-wrap:anywhere">{tool.title}</div>
    {edit && (place && filesOffered()
      ? <a class="link mono" href={href(filePath(placePath(place), 'a:' + agentId, edit))} onClick={onClose}>{edit}</a>
      : <div class="mono">{edit}</div>)}
    {whole && (output === 'failed' ? <div role="alert">{t('thread.tool_output.failed')}</div>
      : output === undefined ? <div role="status">{t('thread.tool_output.loading')}</div>
        : <>
          {output.cut && <div class="muted">{t('thread.tool_output.cut')}</div>}
          <pre class="code" tabIndex={0} style="margin:0;min-width:0;white-space:pre;overflow:auto">{output.text}</pre>
        </>)}
  </Dialog>;
}
