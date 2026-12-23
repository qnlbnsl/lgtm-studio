// The `line` parameter of a link to the Files page (decision of 2026-12-15: evidence of Architecture opens a source location).
import { h, render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, beforeAll, expect, test } from 'vitest';
import { CodeEditor, linePosition } from '../src/editor';
import { fileLine, filePath } from '../src/server/checkouts';

// The test page has no layout, so the editor measures nothing.
beforeAll(() => {
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  Range.prototype.getBoundingClientRect = () => new DOMRect();
});
afterEach(() => { document.body.replaceChildren(); });

test('a link without a line keeps the address that it always had', () => {
  expect(filePath('/r/shop', 'f:main', 'src/app.ts')).toBe('/r/shop/files?checkout=f%3Amain&f=src%2Fapp.ts');
  expect(filePath('/r/shop', 'f:main', 'src/app.ts', 0)).toBe('/r/shop/files?checkout=f%3Amain&f=src%2Fapp.ts');
  expect(filePath('/p/one', 'a:lead', 'a b.md', -3)).toBe('/p/one/files?checkout=a%3Alead&f=a+b.md');
});

test('a link with a line adds the line after the checkout and the file', () => {
  expect(filePath('/r/shop', 'f:main', 'src/app.ts', 42)).toBe('/r/shop/files?checkout=f%3Amain&f=src%2Fapp.ts&line=42');
  expect(filePath('/r/shop', 'f:main', 'src/app.ts', 7.9)).toBe('/r/shop/files?checkout=f%3Amain&f=src%2Fapp.ts&line=7');
});

test('the page reads the line from its address and ignores anything that is not a line', () => {
  const read = (query: string) => fileLine(new URLSearchParams(query));
  expect(read('checkout=f%3Amain&f=src%2Fapp.ts&line=42')).toBe(42);
  expect(read('f=src%2Fapp.ts')).toBe(0);
  for (const bad of ['0', '-4', '1.5', 'abc', '', '12abc', '9999999999']) expect(read('f=a&line=' + encodeURIComponent(bad))).toBe(0);
  // The other parameters stay as they are.
  const query = new URLSearchParams(filePath('/r/shop', 'f:main', 'src/app.ts', 3).split('?')[1]);
  expect([...query.keys()]).toEqual(['checkout', 'f', 'line']);
});

test('the start of a line is counted in characters, and a line beyond the end is the last line', () => {
  const doc = 'one\ntwo\n\nfour';
  expect(linePosition(doc, 1)).toBe(0);
  expect(linePosition(doc, 2)).toBe(4);
  expect(linePosition(doc, 3)).toBe(8);
  expect(linePosition(doc, 4)).toBe(9);
  expect(linePosition(doc, 99)).toBe(9);
  expect(linePosition(doc, 0)).toBe(-1);
  expect(linePosition(doc, 2.5)).toBe(-1);
});

test('the editor puts the cursor on the linked line and marks it until the cursor moves', () => {
  const host = document.body.appendChild(document.createElement('div'));
  const doc = Array.from({ length: 30 }, (_, at) => `const line${at + 1} = ${at + 1};`).join('\n');
  act(() => render(h(CodeEditor, { doc, path: 'src/app.ts', readOnly: true, line: 12 }), host));
  const editor = host.querySelector<HTMLElement>('.cm-editor')!;
  expect(editor.classList.contains('cm-linked-line')).toBe(true);
  expect(host.querySelector('.cm-activeLine')?.textContent).toBe('const line12 = 12;');
  // Another line of the same file moves the mark.
  act(() => render(h(CodeEditor, { doc, path: 'src/app.ts', readOnly: true, line: 20 }), host));
  expect(host.querySelector('.cm-activeLine')?.textContent).toBe('const line20 = 20;');
  expect(editor.classList.contains('cm-linked-line')).toBe(true);
  // The same file without a line keeps the cursor and removes the mark.
  act(() => render(h(CodeEditor, { doc, path: 'src/app.ts', readOnly: true }), host));
  expect(editor.classList.contains('cm-linked-line')).toBe(false);
  expect(host.querySelector('.cm-activeLine')?.textContent).toBe('const line20 = 20;');
  act(() => render(null, host));
});

test('an editor without a line marks nothing', () => {
  const host = document.body.appendChild(document.createElement('div'));
  act(() => render(h(CodeEditor, { doc: 'a\nb\nc', path: 'notes.md' }), host));
  expect(host.querySelector('.cm-editor')!.classList.contains('cm-linked-line')).toBe(false);
  act(() => render(null, host));
});
