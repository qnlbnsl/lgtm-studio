import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseSync, traverse } from '@babel/core';
import { expect, test } from '@playwright/test';

const sourceRoot = fileURLToPath(new URL('../src/', import.meta.url));
const shared = 'thread.tsx';

function* sources(directory: string): Generator<string> {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) yield* sources(path);
    else if (/\.[jt]sx?$/.test(entry.name)) yield path;
  }
}

const oldComponents = new Set(['Conversation', 'Thread', 'LeadRows', 'LeadText']);
// The sign-in log, the message board and the terminal have their own unrelated scrollers.
const unrelatedScrollers = new Set(['live/signin.tsx', 'screens/messages.tsx', 'screens/terminal.tsx']);
const threadClasses = ['mc-thread', 'thread', 'mc-prose'];

test('thread unit 3 has one source for agent thread roots, formatting, and following the end', () => {
  const owners = new Map<string, Set<string>>();
  const removed: string[] = [];
  const record = (feature: string, file: string) => {
    if (!owners.has(feature)) owners.set(feature, new Set());
    owners.get(feature)!.add(file);
  };

  for (const path of sources(sourceRoot)) {
    const file = relative(sourceRoot, path);
    const text = readFileSync(path, 'utf8');
    const ast = parseSync(text, {
      filename: path, babelrc: false, configFile: false,
      parserOpts: { plugins: ['typescript', 'jsx'] },
    })!;
    const snippet = (node: { start?: number | null; end?: number | null }) =>
      text.slice(node.start ?? 0, node.end ?? 0);
    const checkName = (name: string) => {
      if (oldComponents.has(name)) removed.push(`${file} defines ${name}`);
      if (name === 'ThreadView') record(name, file);
    };
    const classes = (value: string) => {
      for (const token of value.split(/\s+/)) if (threadClasses.includes(token)) record(token, file);
    };

    traverse(ast, {
      FunctionDeclaration({ node }) { if (node.id) checkName(node.id.name); },
      ClassDeclaration({ node }) { if (node.id) checkName(node.id.name); },
      VariableDeclarator({ node }) { if (node.id.type === 'Identifier') checkName(node.id.name); },
      JSXOpeningElement({ node }) {
        if (file === shared && node.name.type === 'JSXIdentifier' && node.name.name === 'Rich') {
          record('Rich in the shared renderer', file);
        }
      },
      JSXAttribute(attribute) {
        const name = attribute.node.name;
        if (name.type !== 'JSXIdentifier') return;
        if (name.name === 'data-thread-layout') record(name.name, file);
        if (name.name === 'class' || name.name === 'className') {
          attribute.traverse({
            StringLiteral({ node }) { classes(node.value); },
            TemplateElement({ node }) { classes(node.value.raw); },
          });
        }
      },
      BinaryExpression({ node }) {
        const expression = snippet(node);
        if (!unrelatedScrollers.has(file) && /\bscrollHeight\b/.test(expression)
          && /\bscrollTop\b/.test(expression) && /\bclientHeight\b/.test(expression)) {
          record('scroll-follow arithmetic', file);
        }
      },
      AssignmentExpression({ node }) {
        if (!unrelatedScrollers.has(file) && /\bscrollTop\b/.test(snippet(node.left))
          && /\bscrollHeight\b/.test(snippet(node.right))) {
          record('scroll-follow arithmetic', file);
        }
      },
      NewExpression({ node }) {
        if (!/\bResizeObserver$/.test(snippet(node.callee))) return;
        const callback = node.arguments[0];
        if (file === shared || (callback && /\bscrollHeight\b|\bscrollTop\b/.test(snippet(callback)))) {
          record('follow-end ResizeObserver', file);
        }
      },
    });
  }

  expect.soft(removed, 'The three replaced components and the old formatter are gone.').toEqual([]);
  for (const feature of [...threadClasses, 'data-thread-layout', 'ThreadView', 'Rich in the shared renderer',
    'scroll-follow arithmetic', 'follow-end ResizeObserver']) {
    expect.soft([...(owners.get(feature) ?? [])].sort(), feature).toEqual([shared]);
  }
});
