// Run from the pinned workspace. Decode the checkout independently of the room.
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { isDeepStrictEqual } from 'node:util'
import { unzipSync } from 'fflate'
import { loadFigDataDecompressor } from '@open-pencil/kiwi/fig/container'
import { decodeFigKiwiCanvas } from '@open-pencil/kiwi/fig/parse'

await loadFigDataDecompressor()
const key = guid => guid.sessionID + ':' + guid.localID
function records(bytes) {
  const { nodeChanges, blobs } = decodeFigKiwiCanvas(unzipSync(bytes)['canvas.fig'])
  return { layers: new Map(nodeChanges.map(n => [key(n.guid), n])), blobs }
}

export async function checkImport(original, saved, ids, height) {
  const source = records(await readFile(original))
  const result = records(saved)
  const [first, second] = ids.map(id => result.layers.get(id))
  assert.deepEqual([first.name, second.name, first.size.x, first.size.y], ['Basket', 'Shipping', 421, height])
  const page = node => {
    while (node.type !== 'CANVAS' && node.parentIndex) node = source.layers.get(key(node.parentIndex.guid))
    return node.type === 'CANVAS' ? key(node.guid) : null
  }
  const changed = new Set(ids.map(id => page(source.layers.get(id))))
  assert.equal(changed.size, 2)
  const untouched = new Set()
  assert.equal(result.layers.size, source.layers.size)
  for (const [id, layer] of source.layers) {
    const owner = page(layer)
    if (!owner || changed.has(owner)) continue
    untouched.add(owner)
    assert.ok(isDeepStrictEqual(layer, result.layers.get(id)), 'Changed untouched layer ' + id)
  }
  assert.ok(untouched.size >= 9)
  for (const [i, blob] of source.blobs.entries()) assert.ok(isDeepStrictEqual(blob, result.blobs[i]), 'Changed blob ' + i)
  console.error('Unchanged pages including internal pages', untouched.size, 'blobs', source.blobs.length)
}
