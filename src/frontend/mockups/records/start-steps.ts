export type StartStep = { selector: string; action?: 'click' | 'focus' | 'type'; value?: string };
/** Reaches a state through mounted product controls and names any missing selector. */
export async function startSteps(steps: readonly StartStep[], timeoutMs = 5000): Promise<void> {
  for (const step of steps) {
    const started = performance.now();
    let element: HTMLElement | null;
    while (true) {
      element = document.querySelector<HTMLElement>(step.selector);
      const disabled = element && (step.action === 'click' || step.action === 'type') && element.matches(':disabled, [aria-disabled="true"]');
      if (element && !disabled) break;
      if (performance.now() - started >= timeoutMs) throw new Error('Start step selector was ' + (element ? 'disabled: ' : 'missing: ') + step.selector);
      await new Promise(resolve => setTimeout(resolve, 40));
    }
    if (step.action === 'click') element.click();
    else if (step.action === 'focus') element.focus();
    else if (step.action === 'type') {
      if (!(element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement)) throw new Error('Start step cannot type into selector: ' + step.selector);
      element.focus();
      element.value = step.value ?? '';
      element.dispatchEvent(new Event('input', { bubbles: true }));
      element.dispatchEvent(new Event('change', { bubbles: true }));
    }
  }
}
