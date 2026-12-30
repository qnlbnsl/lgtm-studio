// OpenPencil transforms design markup to a return expression. Decode its
// data and drawing primitives directly. Never compile or execute the source.
import { DESIGN_JSX_ELEMENTS, REKA_ELEMENTS, createElement, designJSXHelpers } from '@open-pencil/design-jsx';

export function drawingElement(program, warnings) {
  const invalid = () => { throw Error('Only declarative drawing markup is supported.'); };
  if (program.body.length !== 1 || program.body[0].type !== 'ReturnStatement') invalid();
  const elements = new Map(DESIGN_JSX_ELEMENTS.map(e => [e.name, e.runtimeType]));
  elements.set('__fragment', '');
  const helpers = designJSXHelpers(warnings);

  function value(node) {
    if (!node) invalid();
    switch (node.type) {
      case 'Literal':
        if (node.value === null || ['string', 'boolean'].includes(typeof node.value) || Number.isFinite(node.value)) return node.value;
        break;
      case 'UnaryExpression':
        if (node.operator === '-' && node.argument.type === 'Literal' && Number.isFinite(node.argument.value)) return -node.argument.value;
        break;
      case 'ArrayExpression':
        return node.elements.map(value);
      case 'ObjectExpression':
        return Object.fromEntries(node.properties.map(p => {
          if (p.kind !== 'init' || p.computed || p.method || p.shorthand) invalid();
          const key = p.key.name ?? p.key.value;
          if (typeof key !== 'string' || ['__proto__', 'constructor', 'prototype'].includes(key)) invalid();
          return [key, value(p.value)];
        }));
      case 'CallExpression': {
        if (node.callee.type !== 'Identifier') invalid();
        const name = node.callee.name;
        if (name === '__h') {
          const [tag, ...args] = node.arguments;
          let type;
          if (tag.type === 'Identifier') type = elements.get(tag.name);
          if (tag.type === 'Literal') type = tag.value;
          if (tag.type === 'MemberExpression' && !tag.computed && Object.hasOwn(REKA_ELEMENTS, tag.object.name) &&
              Object.hasOwn(REKA_ELEMENTS[tag.object.name], tag.property.name)) {
            type = tag.object.name + '.' + tag.property.name;
          }
          if (typeof type !== 'string') invalid();
          return createElement(type, ...args.map(value));
        }
        if (Object.hasOwn(helpers, name)) return helpers[name](...node.arguments.map(value));
      }
    }
    invalid();
  }
  return value(program.body[0].argument);
}
