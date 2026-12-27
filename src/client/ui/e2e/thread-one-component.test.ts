import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseSync, traverse } from '@babel/core';
import { expect, test } from '@playwright/test';

const sourceRoot = fileURLToPath(new URL('../src/', import.meta.url));

function* sources(directory: string): Generator<string> {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) yield* sources(path);
    else if (/\.[jt]sx?$/.test(entry.name)) yield path;
  }
}

test('only the shared ThreadView owns the agent thread root', () => {
  const owners: string[] = [];
  for (const path of sources(sourceRoot)) {
    const text = readFileSync(path, 'utf8');
    if (!text.includes('data-thread-layout')) continue;
    const ast = parseSync(text, {
      filename: path, babelrc: false, configFile: false,
      parserOpts: { plugins: ['typescript', 'jsx'] },
    })!;
    traverse(ast, {
      JSXAttribute(attribute) {
        const { node } = attribute;
        if (node.name.type === 'JSXIdentifier' && node.name.name === 'data-thread-layout') {
          const owner = attribute.getFunctionParent()?.node;
          owners.push(relative(sourceRoot, path));
          expect(owner?.type === 'FunctionDeclaration' && owner.id?.name).toBe('ThreadView');
        }
      },
    });
  }
  expect(owners).toEqual(['thread.tsx']);
});
