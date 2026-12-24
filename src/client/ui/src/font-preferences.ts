const bundledMono = "'JetBrains Mono', ui-monospace, 'SF Mono', Consolas, monospace";

export const fontDefaults = {
  interfaceFont: 'inter',
  terminalFontName: 'JetBrains Mono',
  termFont: 13,
  terminalLigatures: false,
} as const;

export const terminalFontSuggestions = [fontDefaults.terminalFontName, 'MesloLGS NF', 'Fira Code', 'Menlo'] as const;

export const minTerminalSize = 9;
export const maxTerminalSize = 24;

export function normalizeTerminalFontName(value: unknown): string {
  if (typeof value !== 'string') return fontDefaults.terminalFontName;
  return Array.from(value.trim()).slice(0, 100).join('').trimEnd();
}

export function clampTerminalSize(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return fontDefaults.termFont;
  return Math.min(maxTerminalSize, Math.max(minTerminalSize, Math.round(value)));
}

export function terminalFontStack(value: unknown): string {
  const name = normalizeTerminalFontName(value);
  if (!name || name.toLowerCase() === fontDefaults.terminalFontName.toLowerCase()) return bundledMono;
  // xterm also puts the stack into a stylesheet. Serialize the name as a CSS string.
  const escaped = Array.from(name, (char) => {
    const code = char.charCodeAt(0);
    if (code < 32 || code === 127) return `\\${code.toString(16)} `;
    if (char === '"' || char === '\\') return '\\' + char;
    return char;
  }).join('');
  return `"${escaped}", ${bundledMono}`;
}
