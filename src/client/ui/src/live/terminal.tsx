import type { ITerminalOptions, ITerminalInitOnlyOptions, Terminal as XTerminal } from '@xterm/xterm';

let xtermLoad: Promise<typeof import('@xterm/xterm')> | undefined;

/** The same renderer and theme for server shells and sign-in programs. */
export async function newXterm(options: ITerminalOptions & ITerminalInitOnlyOptions): Promise<XTerminal> {
  const { Terminal } = await (xtermLoad ??= Promise.all([
    import('@xterm/xterm'), import('@xterm/xterm/css/xterm.css'),
  ]).then(([module]) => module));
  const style = getComputedStyle(document.documentElement);
  return new Terminal({
    fontFamily: style.getPropertyValue('--font-mono').trim() || 'monospace', lineHeight: 1.2,
    cursorBlink: true, logLevel: 'off', allowProposedApi: false,
    theme: {
      background: style.getPropertyValue('--color-term-bg').trim() || '#181818',
      foreground: style.getPropertyValue('--color-term-text').trim() || '#dddddd',
    },
    ...options,
  });
}

/** Measures how many terminal cells fit in a visible terminal host. */
export function measureXterm(el: HTMLElement, term: XTerminal, font: number) {
  if (!el.clientWidth || !el.clientHeight) return undefined;
  const cells = term.element?.querySelector<HTMLElement>('.xterm-screen');
  const style = getComputedStyle(el);
  const width = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) - 14;
  const height = el.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
  const cellWidth = (cells?.clientWidth ?? 0) / term.cols || font * 0.6;
  const cellHeight = (cells?.clientHeight ?? 0) / term.rows || font * 1.2;
  return { cols: Math.floor(width / cellWidth), rows: Math.floor(height / cellHeight) };
}


