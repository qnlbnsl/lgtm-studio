#!/usr/bin/env node
// Print the preview checks that prove the wait and every placement selector of the design capture lists.
// Usage: node check-design-placements.mjs <list.json> [state ...]
// A line names the screen, the state and the arguments for read_design_record: route, clicks, style_selector and
// style_properties. The first click waits for the hover target of the state. A missing placement fails the check.
// The check proves that a placement exists. It does not prove that its first match is visible.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const LIMIT = 200; // Characters that the preview tool takes in one selector.
const [file, ...names] = process.argv.slice(2);
if (!file) throw new Error('Usage: node check-design-placements.mjs list.json [state ...]');

/** Finds the first :has(...) of a selector, outside :not(...), with its matching bracket. */
function firstHas(selector) {
  const start = selector.search(/(?<!:not\():has\(/);
  if (start < 0) return null;
  let depth = 0;
  for (let end = start + 4; end < selector.length; end++) {
    if (selector[end] === '(') depth++;
    if (selector[end] === ')' && --depth === 0) return { before: selector.slice(0, start), inner: selector.slice(start + 5, end), after: selector.slice(end + 1) };
  }
  throw new Error('Unbalanced selector: ' + selector);
}

/** CSS does not take :has inside :has. "A:has(B) C" becomes "A B" and "A C", which is the same where A is unique. */
function flat(selector) {
  const has = firstHas(selector);
  if (!has) return [selector];
  const inner = `${has.before} ${has.inner}`;
  return [...flat(inner), ...(has.after ? flat(has.before + has.after) : [])];
}

/** The element that the hover names, without its conditions. */
function bare(selector) {
  let rest = selector.replace(/:not\(:has\((?:[^()]|\([^()]*\))*\)\)/g, '');
  for (let has = firstHas(rest); has; has = firstHas(rest)) rest = has.before + has.after;
  return rest.replace(/^html\s+/, '');
}

const states = JSON.parse(readFileSync(resolve(file), 'utf8')).flatMap(screen => screen.states.map(state => ({ screen: screen.id, ...state })));
for (const name of names) if (!states.some(state => state.name === name)) throw new Error(`Unknown state: ${name}`);

for (const state of states.filter(state => !names.length || names.includes(state.name))) {
  if (state.clicks?.length) throw new Error(`${state.screen}/${state.name}: this check does not support clicks of the list.`);
  const placed = [...new Set(state.instances.flatMap(item => flat(item.selector)))].map(selector => `:has(${selector})`);
  const dialog = state.instances.some(item => /^\.dialog/.test(item.selector));
  // A click in an open menu would run a command. The label of the current map level does nothing.
  const menu = state.hover && bare(state.hover).endsWith('[role="menu"]');
  const target = menu ? '.archb-crumb.here' : state.hover ? bare(state.hover) : dialog ? '.dialog-head h2' : '.crumbs > .here';
  const groups = [];
  for (const part of placed.sort((a, b) => b.length - a.length)) {
    const free = groups.find(group => `html${group.join('')}${part} ${target}`.length <= LIMIT);
    if (free) free.push(part); else groups.push([part]);
  }
  const wait = menu ? [state.hover.slice(0, -bare(state.hover).length) + target] : state.hover ? [state.hover] : [];
  if (wait.some(selector => selector.length > LIMIT)) throw new Error(`${state.screen}/${state.name}: the hover is too long.`);
  do {
    const clicks = [...wait];
    while (clicks.length < 3 && (groups.length > 1 || (!clicks.length && groups.length))) clicks.push(`html${groups.shift().join('')} ${target}`);
    if (clicks.length === 0) clicks.push(target);
    console.log(JSON.stringify({ screen: state.screen, state: state.name, route: state.route, clicks,
      style_selector: 'html' + (groups.shift() ?? []).join(''), style_properties: ['display'] }));
  } while (groups.length);
}
