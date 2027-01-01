// Record numbers are private to one immutable file. Zero means absent. Keep edges
// in packed columns so even a document with hundreds of thousands of records
// needs no JavaScript object or children array for each one.
export class DrawingReadError extends Error {
  constructor(code, message) {
    super(message);
    this.code = code;
  }
}

export function requireRead(ok, code, message) {
  if (!ok) throw new DrawingReadError(code, message);
}

export function bound(value, maximum, reason) {
  requireRead(Number.isSafeInteger(value) && value > 0 && value <= maximum, 'limit', reason);
  return value;
}

export function recordDirectory(count, limits = {}) {
  const maxDepth = bound(limits.maxDepth ?? 96, 128, 'Invalid hierarchy limit.');
  const maxSelected = bound(limits.maxSelected ?? 12000, 24000, 'Invalid selection limit.');
  const maxExpanded = bound(limits.maxExpanded ?? 32000, 64000, 'Invalid instance limit.');
  bound(count, Math.min(limits.maxRecords ?? 500000, 500000), 'Too many drawing records.');

  const column = () => new Uint32Array(count + 1);
  const parent = column(), first = column(), next = column(), master = column();
  const starts = column(), ends = column();
  const ids = [], types = [], positions = [], base = [], links = new Map(), reverse = new Map();
  const numbers = new Map();
  let rows = 0, document;
  function number(id) {
    let i = numbers.get(id);
    if (!i) {
      i = numbers.size + 1;
      requireRead(i <= count && id, 'invalid', 'Missing drawing record.');
      numbers.set(id,i);
      ids[i] = id;
    }
    return i;
  }

  function use(i, target) {
    if (!reverse.has(target)) reverse.set(target,[]);
    reverse.get(target).push(i);
    return target;
  }

  function add({id,type,position,parent:owner,master:definition,links:targets,start,end}) {
    const i = number(id);
    requireRead(type && !types[i] && end > start, 'invalid', 'Invalid or duplicate drawing record.');
    rows++;
    types[i] = type;
    positions[i] = position;
    starts[i] = start;
    ends[i] = end;
    if (type === 'DOCUMENT') {
      requireRead(!owner && !document, 'invalid', 'Invalid document root.');
      document = i;
    } else {
      const p = number(owner);
      parent[i] = p;
      next[i] = first[p];
      first[p] = i;
    }
    if (type === 'CANVAS' || type === 'DOCUMENT' || type === 'VARIABLE' || type === 'VARIABLE_SET') {
      base.push(i);
      bound(base.length,maxSelected,'Too many shared records.');
    }
    if (definition) master[i] = use(i,number(definition));
    if (targets?.length) links.set(i,targets.map(t => use(i,number(t))));
  }

  function finish() {
    requireRead(document && rows === count, 'invalid', 'Incomplete drawing.');
    for (let i=1; i<=count; i++) {
      if (types[i] === 'INSTANCE' || master[i]) {
        requireRead(types[i] === 'INSTANCE' && types[master[i]] === 'SYMBOL',
          'invalid', 'Missing instance definition.');
      }
      let depth = 0;
      for (let p=i; p; p=parent[p]) {
        requireRead(p !== i || !depth, 'invalid', 'Cyclic parent chain.');
        bound(++depth,maxDepth,'Drawing hierarchy is too deep.');
      }
    }
    const idOf = i => ids[i];
    const record = id => {
      const i = numbers.get(id);
      if (!i) return;
      return {id,type:types[i],parent:ids[parent[i]],position:positions[i],
        master:ids[master[i]],links:(links.get(i) ?? []).map(idOf),start:starts[i],end:ends[i]};
    };
    function children(id) {
      const result = [];
      for (let i=first[numbers.get(id)]; i; i=next[i]) result.push(i);
      return result.sort((a,b) => positions[a] < positions[b] ? -1 :
        positions[a] > positions[b] ? 1 : starts[a]-starts[b]).map(idOf);
    }

    // Count the expanded subtree even when another instance already selected
    // this definition. Navigation can cycle, so follow links in a separate queue.
    function select(roots) {
      requireRead(Array.isArray(roots) && roots.length, 'invalid', 'Expected drawing roots.');
      bound(roots.length,maxSelected,'Too many requested roots.');
      const wanted = new Set(base), pending = new Set(), expanded = new Map();
      let total = 0;
      const include = i => {
        wanted.add(i);
        bound(wanted.size,maxSelected,'Too many selected records.');
      };
      const charge = n => {
        total += n;
        bound(total,maxExpanded,'Instance expansion exceeds the drawing limit.');
      };
      function visit(i,depth) {
        bound(depth,maxDepth,'Drawing hierarchy is too deep.');
        const earlier = expanded.get(i);
        if (earlier) {
          requireRead(earlier.size, 'invalid', 'Cyclic component reference.');
          bound(depth+earlier.depth-1,maxDepth,'Nested component is too deep.');
          return earlier;
        }
        const node = {size:0,depth:1};
        expanded.set(i,node);
        include(i);
        let size = 1;
        const append = child => {
          const part = visit(child,depth+1);
          size += part.size;
          bound(size,maxExpanded,'Instance expansion exceeds the drawing limit.');
          node.depth = Math.max(node.depth,part.depth+1);
        };
        for (let c=first[i]; c; c=next[c]) append(c);
        if (master[i]) append(master[i]);
        if (types[i] === 'SYMBOL') {
          for (let p=parent[i]; p; p=parent[p]) include(p);
          charge(size);
        }
        for (const target of links.get(i) ?? []) pending.add(target);
        node.size = size;
        return node;
      }

      for (const id of roots) pending.add(numbers.get(id));
      for (const i of pending) {
        requireRead(i,'invalid','Unknown drawing root.');
        requireRead(types[i] === 'FRAME' || types[i] === 'SYMBOL',
          'unsupported','Expected a screen or a component.');
        for (let p=parent[i]; p; p=parent[p]) include(p);
        const part = visit(i,1);
        if (types[i] !== 'SYMBOL') charge(part.size);
      }
      // Ancestors with layout or component semantics require their own siblings.
      // Do not cut a partial subtree out of such a container.
      for (const i of wanted) {
        if (!expanded.has(i) && !baseTypes.has(types[i]) && types[i] !== 'SECTION') {
          throw new DrawingReadError('unsupported','Incomplete layout or component context.');
        }
      }
      return [...wanted].sort((a,b)=>starts[a]-starts[b]).map(idOf);
    }
    return {size:count, has:id=>numbers.has(id), record, children, select,
      users:id=>(reverse.get(numbers.get(id)) ?? []).map(idOf)};
  }
  return {add,finish};
}

const baseTypes = new Set(['DOCUMENT','CANVAS','VARIABLE','VARIABLE_SET']);

// Split only at root boundaries. Each projection still contains the complete
// dependency graph of the root whose proof it evaluates. Release a projection
// before reading the next one, even when many teams share the same master.
export async function proveSelections(reader, roots, proofsFor) {
  const same = new Set();
  async function batch(ids) {
    let projection;
    try {
      projection = await reader.read(ids);
    } catch (error) {
      if (!(error instanceof DrawingReadError) || error.code !== 'limit') throw error;
      if (ids.length === 1) return;
      const middle = Math.floor(ids.length / 2);
      await batch(ids.slice(0, middle));
      globalThis.Bun?.gc(true);
      await batch(ids.slice(middle));
      return;
    }
    const prove = proofsFor(projection.graph);
    for (const id of ids) for (const key of prove(id)) same.add(key);
  }
  if (roots.length) await batch(roots);
  return [...same];
}
