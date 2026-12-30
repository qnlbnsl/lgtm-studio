// Title: Project end-result — draft
import { prepare } from '../../host/runtime';
prepare('light', '/p/rules/end-result');
const { projectPage, control } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/rules/end-result', server => statusState(server, 'end-result', 'draft'));

// On a narrow screen the draft starts beside its lead. Reveal the actual document.
if (matchMedia('(max-width: 1100px)').matches) {
  const toggle = await control('button.tab-start');
  if (toggle.getAttribute('aria-pressed') === 'true') toggle.click();
}
