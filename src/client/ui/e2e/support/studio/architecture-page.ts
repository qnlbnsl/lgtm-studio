// Writes an exported Architecture page with the shell, the style and the viewer of the real server, so
// that the page of the test server behaves as the page of the Go server. The three files live in
// src/server/internal/architecture/graph/offline, and this module reads them once.
//
// The data goes into a script element of the type application/json with <, > and & written as escapes,
// as encoding/json writes them, so no text of the graph can end that element.
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import type { PageData } from './architecture-page-data.ts';

const folder = new URL('../../../../../server/internal/architecture/graph/offline/', import.meta.url);
let files: { shell: string; style: string; script: string } | undefined;
const load = () => files ??= {
  shell: readFileSync(new URL('page.html', folder), 'utf8'),
  style: readFileSync(new URL('viewer.css', folder), 'utf8'),
  script: readFileSync(new URL('viewer.js', folder), 'utf8'),
};

const hash = (text: string) => `'sha256-${createHash('sha256').update(text, 'utf8').digest('base64')}'`;
const escapeHtml = (text: string) => text.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&#34;', "'": '&#39;' })[c]!);
const escapeJson = (json: string) => json.replace(new RegExp('[<>&' + String.fromCharCode(0x2028, 0x2029) + ']', 'g'), (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'));

/** The bytes of one page. */
export function renderPage(data: PageData): Uint8Array {
  const { shell, style, script } = load();
  const policy = `default-src 'none'; script-src ${hash(script)}; style-src ${hash(style)}; img-src data:; base-uri 'none'; form-action 'none'`;
  const values: Record<string, string> = {
    Policy: escapeHtml(policy), Title: escapeHtml('Architecture of ' + data.title), Style: style, Script: script, Data: escapeJson(JSON.stringify(data)),
  };
  return new TextEncoder().encode(shell.replace(/\{\{\.(\w+)\}\}/g, (_, name: string) => values[name] ?? ''));
}
