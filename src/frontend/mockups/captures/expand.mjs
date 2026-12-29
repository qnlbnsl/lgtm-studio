#!/usr/bin/env node
// Expand project capture lists against the shared master files beside this script.
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { resolve, dirname } from 'node:path';
const here = dirname(fileURLToPath(import.meta.url));
const read = async path => JSON.parse(await readFile(path, 'utf8'));
const fail = message => { throw new Error(message); };
async function main() {
  const [file, ...names] = process.argv.slice(2);
  if (!file) fail('Usage: node expand.mjs list.json [page ...]');
  const [pages, shell, entries] = await Promise.all([
    read(resolve(here, 'project-keys.json')), read(resolve(here, 'project-shell.json')), read(resolve(file)),
  ]);
  const shared = await Promise.all(['shared-keys', 'shared-basics', 'shared-content', 'shared-work'].map(name => read(resolve(here, `${name}.json`))));
  const [keys, ...catalogs] = shared;
  const masters = new Map(catalogs.flat().map(item => [item.id, item]));
  const selected = names.length ? names.map(name => entries.find(item => item.page === name) ?? fail(`Unknown page: ${name}`)) : entries;
  const seen = new Set();
  const states = selected.map(entry => {
    const page = pages.find(item => item.page === entry.page);
    if (!page) fail(`Unknown page: ${entry.page}`);
    if (seen.has(page.page)) fail(`Duplicate page: ${page.page}`);
    seen.add(page.page);
    if (!entry.wait) fail(`Missing wait selector: ${page.page}`);
    const rest = entry.rest ?? (entry.wait.startsWith('.dialog') ? '.dialog-head h2' : '.side-foot .side-server');
    const hover = `${entry.wait} >> xpath=ancestor::html >> css=${rest}`;
    const placements = (entry.sets ?? []).flatMap(name => shell.sets[name] ?? fail(`Unknown placement set: ${name}`))
      .filter(item => !(entry.without ?? []).includes(item.selector)).concat(entry.instances ?? []);
    const selectors = new Set();
    const instances = placements.map(item => {
      if (selectors.has(item.selector)) fail(`Duplicate placement selector: ${item.selector}`);
      selectors.add(item.selector);
      const master = masters.get(item.component);
      if (!master || !keys[item.component]) fail(`Unknown master: ${item.component}`);
      const state = master.states.find(state => state.name === item.state);
      if (!state || !keys[item.component].states[item.state]) fail(`Unknown master state: ${item.component}/${item.state}`);
      if (!item.state.endsWith('-field')) fail(`Expected light master state: ${item.component}/${item.state}`);
      const defaults = new Set((state.defaults ?? []).map(text => text.property));
      const overridden = new Set();
      for (const text of item.overrides ?? []) {
        if (!defaults.has(text.property)) fail(`Unknown text name: ${item.component}/${item.state}/${text.property}`);
        if (overridden.has(text.property) || typeof text.value !== 'string') fail(`Invalid text override: ${text.property}`);
        overridden.add(text.property);
      }
      return { selector: item.selector, key: keys[item.component].states[item.state], overrides: item.overrides ?? [] };
    });
    return { key: page.key, script: { route: page.route, ...(entry.clicks && { clicks: entry.clicks }), hover, ...(entry.focus && { focus: entry.focus }), instances } };
  });
  const output = JSON.stringify(states);
  if (states.length > 128 || Buffer.byteLength(output) > 65536) fail('Capture exceeds 128 states or 64 KiB; split with explicit page arguments into smaller lists.');
  process.stdout.write(output + '\n');
}
main().catch(error => { process.stderr.write(String(error.message).split('\n')[0] + '\n'); process.exitCode = 1; });
