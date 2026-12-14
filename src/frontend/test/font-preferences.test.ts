import { afterEach, expect, test } from 'vitest';
import { emptyState } from '../src/data';
import { clampTerminalSize, fontDefaults, terminalFontStack } from '../src/font-preferences.ts';

afterEach(() => localStorage.clear());

test('the selected family comes before the bundled fallback', () => {
  expect(terminalFontStack('MesloLGS NF')).toBe(`"MesloLGS NF", 'JetBrains Mono', ui-monospace, 'SF Mono', Consolas, monospace`);
});

test('quotes, backslashes and CSS punctuation stay inside one family', () => {
  expect(terminalFontStack('Name"; }\\Next')).toBe(
    String.raw`"Name\"; }\\Next", 'JetBrains Mono', ui-monospace, 'SF Mono', Consolas, monospace`,
  );
  expect(terminalFontStack('Line\nBreak')).toMatch(/^"Line\\a Break", /);
});

test('terminal size stays within 9 to 24 whole pixels', () => {
  expect(clampTerminalSize(6)).toBe(9);
  expect(clampTerminalSize(15)).toBe(15);
  expect(clampTerminalSize(15.6)).toBe(16);
  expect(clampTerminalSize(30)).toBe(24);
  expect(clampTerminalSize(NaN)).toBe(13);
  expect(clampTerminalSize('15')).toBe(13);
});

test('the default uses the bundled fonts, 13 pixels and no ligatures', () => {
  expect(fontDefaults).toEqual({
    interfaceFont: 'inter', terminalFontName: 'JetBrains Mono', termFont: 13, terminalLigatures: false,
  });
  const bundled = "'JetBrains Mono', ui-monospace, 'SF Mono', Consolas, monospace";
  expect(terminalFontStack(fontDefaults.terminalFontName)).toBe(bundled);
  expect(terminalFontStack('  ')).toBe(bundled);
  expect(terminalFontStack(null)).toBe(bundled);
});

test('startup keeps a size saved under the original terminal-size key', () => {
  localStorage.setItem('lgtm-mock:termFont', '17');
  expect(emptyState().prefs.termFont).toBe(17);
});

test('startup trims and limits a saved terminal font name', () => {
  localStorage.setItem('lgtm-mock:terminalFontName', JSON.stringify(`  ${'A'.repeat(100)} extra  `));
  expect(emptyState().prefs.terminalFontName).toBe('A'.repeat(100));
});
