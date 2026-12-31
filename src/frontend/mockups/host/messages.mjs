// Use the compiled text, including any escapes, without evaluating the bundle.
function text(node) {
  if (node.type === 'StringLiteral') return node.value;
  if (node.type === 'TemplateLiteral' && !node.expressions.length) return node.quasis[0].value.cooked;
  throw new Error('Expected a literal string in the message catalog.');
}

function properties(object, plural = false) {
  const result = new Map();
  for (const field of object.properties) {
    const name = field.key?.type === 'StringLiteral' ? field.key.value : plural && field.key?.name;
    if (field.type !== 'ObjectProperty' || field.computed || field.shorthand ||
        !name || name === '__proto__' || result.has(name)) throw new Error('Invalid or duplicate message catalog key.');
    result.set(name, field.value);
  }
  return result;
}

function render(object) {
  const lines = ['const messages={__proto__:null,'];
  for (const [key, value] of properties(object)) {
    let encoded;
    if (value.type === 'ObjectExpression') {
      const forms = properties(value, true);
      if (forms.size !== 2 || !forms.has('one') || !forms.has('other')) throw new Error('Unsupported plural in the message catalog.');
      encoded = JSON.stringify({one:text(forms.get('one')), other:text(forms.get('other'))});
    } else encoded = '()=>' + JSON.stringify(text(value));
    lines.push(JSON.stringify(key) + ':' + encoded + ',');
  }
  lines.push('};', 'export default function message(key){const value=messages[key];return typeof value==="function"?value():value}', '');
  return lines.join('\n');
}

// A single large top-level object supplies every translation in the website
// chunk. Check the binding, since minification reuses names in other scopes.
export function extractMessages(source, babel) {
  const ast = babel.parseSync(source, {sourceType:'module', configFile:false, babelrc:false});
  const candidates = ast.program.body.filter(node => node.type === 'VariableDeclaration' &&
    node.declarations.some(d => d.init?.type === 'ObjectExpression' && d.init.properties.length >= 1000));
  const [statement] = candidates;
  if (candidates.length !== 1 || statement.declarations.length !== 1 || statement.declarations[0].id.type !== 'Identifier') {
    throw new Error('Expected one standalone message catalog in the website chunk.');
  }
  const [{ id:{name}, init }] = statement.declarations;
  const messages = render(init);
  let binding;
  babel.traverse(ast, { Program(path) { binding = path.scope.getBinding(name); path.stop(); } });
  const [ref] = binding.referencePaths;
  const read = ref?.parentPath, fn = ref?.getFunctionParent();
  if (!binding.constant || binding.referencePaths.length !== 1 || !read.isMemberExpression({computed:true}) ||
      read.node.object !== ref.node || read.node.property.type !== 'Identifier' ||
      !read.parentPath.isVariableDeclarator() || read.parentPath.node.init !== read.node ||
      !fn?.isFunctionDeclaration() || !fn.parentPath.isProgram() || fn.node.start < statement.end ||
      fn.node.params[0]?.type !== 'Identifier' || ref.scope.getBinding(read.node.property.name)?.identifier !== fn.node.params[0]) {
    throw new Error('Expected one direct lookup by key in the message catalog.');
  }
  // Splice both ranges so all unrelated bytes in the historical build survive.
  const website = source.slice(0, statement.start) + 'import ' + name + ' from"./website.messages.mjs";' +
    source.slice(statement.end, read.node.start) + name + '(' + read.node.property.name + ')' + source.slice(read.node.end);
  return {website, messages};
}
