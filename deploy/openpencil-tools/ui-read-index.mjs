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

// Both packaged workers can release a previous large projection before
// reading the next one. The Node bundle enables its explicit collection hook.
export function releaseProjection() {
  if (globalThis.Bun) Bun.gc(true);
  else globalThis.gc?.();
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
  const definitions = new Map(), swaps = new Map();
  let rows = 0, document;
  const sessions = new Set();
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

  // Only records and their structural parents consume numbered slots.
  // Resolve optional references after all forward declarations are known.
  function use(i, id) {
    const target = numbers.get(id);
    if (!target) {
      // Do not accidentally make a dangling reference live on the next edit.
      sessions.add(Number.parseInt(id,10));
      return 0;
    }
    if (!reverse.has(target)) reverse.set(target,[]);
    reverse.get(target).push(i);
    return target;
  }

  function add({id,type,position,parent:owner,master:definition,links:targets,overrides,start,end}) {
    const i = number(id);
    requireRead(type && !types[i] && end > start, 'invalid', 'Invalid or duplicate drawing record.');
    rows++;
    sessions.add(Number.parseInt(id,10));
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
    if (definition) definitions.set(i,definition);
    if (targets?.length) links.set(i,targets.filter(t=>t!=='4294967295:4294967295'));
    if (overrides) swaps.set(i,[...overrides]);
  }

  function finish() {
    requireRead(document && rows === count, 'invalid', 'Incomplete drawing.');
    for (let i=1; i<=count; i++) {
      if (definitions.has(i)) {
        master[i] = use(i,definitions.get(i));
        requireRead(types[i]==='INSTANCE' && (!master[i] || types[master[i]]==='SYMBOL'),
          'invalid','Invalid instance definition.');
      }
      if (swaps.has(i)) for (const id of new Set(swaps.get(i))) use(i,id);
      for (const id of links.get(i) ?? []) use(i,id);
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
        master:definitions.get(i),swaps:swaps.get(i)?.slice(),links:[...(links.get(i) ?? [])],start:starts[i],end:ends[i]};
    };
    function children(id) {
      const result = [];
      for (let i=first[numbers.get(id)]; i; i=next[i]) result.push(i);
      return result.sort((a,b) => positions[a] < positions[b] ? -1 :
        positions[a] > positions[b] ? 1 : starts[a]-starts[b]).map(idOf);
    }

    // Layout needs each board's direct children for positioning, including the
    // last sibling's order key. Its neighbors' contents stay in the archive.
    const headers = [];
    function board(i) {
      for (let r=first[i]; r; r=next[r]) {
        headers.push(r);
        if (types[r]==='SECTION') board(r);
      }
    }
    for (const i of base) if (types[i]==='CANVAS') board(i);
    const boards = new Set(headers);
    function owner(id) {
      for (let i=numbers.get(id); i; i=parent[i]) if (types[i]==='SYMBOL' || boards.has(i)) return ids[i];
    }

    // Walk from the inside out. References from prototype links do not
    // inherit component changes. Reject a cycle even if no screen uses it.
    function dependents(roots) {
      const active = new Set(), done = new Set(), screens = new Set(), masters = [];
      function walk(id,depth) {
        if (done.has(id)) return;
        bound(depth,maxDepth,'Component dependencies are too deep.');
        requireRead(!active.has(id),'invalid','Cyclic component reference.');
        const i = numbers.get(id);
        requireRead(types[i]==='SYMBOL','invalid','Missing component definition.');
        active.add(id);
        for (const user of reverse.get(i) ?? []) {
          if (master[user]!==i && !swaps.get(user)?.includes(id)) continue;
          const root = owner(ids[user]), type = types[numbers.get(root)];
          if (type==='SYMBOL') walk(root,depth+1);
          else {
            requireRead(type==='FRAME' || type==='INSTANCE' && root===ids[user],'unsupported','Instance outside an import root.');
            screens.add(root);
          }
        }
        active.delete(id);
        done.add(id);
        masters.push(id);
      }
      for (const id of roots) walk(id,1);
      return {masters:masters.reverse(),screens:[...screens]};
    }

    // Count the expanded subtree even when another instance already selected
    // this definition. Navigation can cycle, so follow links in a separate queue.
    function select(roots,{layout=false,links:follow=true,branches=false,peers} = {}) {
      requireRead(Array.isArray(roots) && (roots.length || layout), 'invalid', 'Expected drawing roots.');
      if (roots.length) bound(roots.length,maxSelected,'Too many requested roots.');
      const wanted = new Set(base), pending = new Set(), expanded = new Map();
      let total = 0;
      // A check hashes direct destinations and their masters. Further links
      // need their destination headers only to preserve the interaction.
      const requested = new Set(roots.map(id=>numbers.get(id))), destinations = new Set();
      const folders = new Set();
      let headersOnly = follow==='headers';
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
        if (types[i]==='INSTANCE') {
          requireRead(master[i],'unsupported','Missing instance definition.');
          append(master[i]);
        }
        // Swapping an inner component is an override on its outer instance.
        // Keep the original definition and charge each expanded replacement.
        for (const id of swaps.get(i) ?? []) {
          const target = numbers.get(id);
          requireRead(types[target]==='SYMBOL','unsupported','Missing swapped definition.');
          append(target);
        }
        if (types[i] === 'SYMBOL') {
          for (let p=parent[i]; p; p=parent[p]) {
            include(p);
            if (types[p]==='FRAME') folders.add(p);
          }
          charge(size);
        }
        if (follow) for (const id of links.get(i) ?? []) {
          const target = numbers.get(id);
          // A guard preserves the serialized action, including a deleted
          // destination. Only a check following that edge needs its target.
          if (!target && headersOnly) continue;
          requireRead(target,'unsupported','Missing navigation destination.');
          if (headersOnly) {
            requireRead(types[target]==='FRAME' && boards.has(target),'unsupported','Unsupported navigation destination.');
            destinations.add(target);
          } else pending.add(target);
        }
        node.size = size;
        return node;
      }

      for (const id of requested) pending.add(id);
      for (const i of pending) {
        if (follow==='direct' && !requested.has(i)) headersOnly = true;
        requireRead(i,'invalid','Unknown drawing root.');
        requireRead(types[i] === 'FRAME' || types[i] === 'SYMBOL' || branches && types[i]==='INSTANCE',
          'unsupported','Expected a screen or a component.');
        if (types[i]==='FRAME' && !branches) {
          requireRead(boards.has(i),'unsupported','Incomplete layout or component context.');
        }
        for (let p=parent[i]; p; p=parent[p]) include(p);
        const part = visit(i,1);
        if (types[i] !== 'SYMBOL') charge(part.size);
      }
      // Ancestors with layout or component semantics require their own siblings.
      // Do not cut a partial subtree out of such a container.
      for (const i of wanted) {
        if (!expanded.has(i) && !baseTypes.has(types[i]) && types[i] !== 'SECTION' &&
            !folders.has(i) && !(branches && types[i]==='FRAME')) {
          throw new DrawingReadError('unsupported','Incomplete layout or component context.');
        }
      }
      for (const target of destinations) for (let p=target;p;p=parent[p]) include(p);
      if (layout) for (const i of headers) {
        // The writer uses just the bounds of loose objects for layout.
        include(i);
      }
      // A component placed inside a library frame can grow into a sibling.
      // Layout needs each direct peer's bounds without opening its descendants.
      if (layout && peers) for (const i of requested) {
        if (types[i]!=='SYMBOL' || types[parent[i]]!=='FRAME') continue;
        for (let c=first[parent[i]]; c; c=next[c]) if (!wanted.has(c)) {
          include(c);
          peers.add(ids[c]);
        }
      }
      return [...wanted].sort((a,b)=>starts[a]-starts[b]).map(idOf);
    }
    return {size:count, has:id=>numbers.has(id), record, children, select, owner, dependents,
      ids:()=>numbers.keys(), headers:() => headers.map(idOf), sessionUsed:id=>sessions.has(id),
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
      projection = await reader.read(ids,{links:'direct'});
    } catch (error) {
      if (!(error instanceof DrawingReadError) || !['limit','unsupported'].includes(error.code)) throw error;
      if (ids.length === 1) return;
      const middle = Math.floor(ids.length / 2);
      await batch(ids.slice(0, middle));
      releaseProjection();
      await batch(ids.slice(middle));
      return;
    }
    const prove = proofsFor(projection.graph);
    for (const id of ids) for (const key of prove(id)) same.add(key);
  }
  if (roots.length) await batch(roots);
  return [...same];
}

// Each check requires its own complete dependency set. A board moved into a
// non-selected frame or an oversized component should affect only its own job.
// Consume projections serially, in request order, without retaining the batch.
export async function checkSelections(reader,jobs,consume) {
  async function batch(group) {
    const ids = group.flatMap(j=>[j.Node,...Object.values(j.Masters)]).filter(reader.has);
    let part;
    try {
      if (ids.length) part = await reader.read(ids,{links:'direct'});
    } catch (error) {
      if (!(error instanceof DrawingReadError)) throw error;
      if (group.length===1) return consume(group,undefined,error);
      const mid = Math.floor(group.length/2);
      if (await batch(group.slice(0,mid))===false) return false;
      releaseProjection();
      return batch(group.slice(mid));
    }
    return consume(group,part);
  }
  if (jobs.length) await batch(jobs);
}
