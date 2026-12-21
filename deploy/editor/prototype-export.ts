// Saving prototype links: a link names its destination by a GUID that spells the destination
// layer's ID, so on saving it is replaced by the GUID the destination is saved under. A
// destination the document does not hold keeps the GUID it had, since it may name a layer that
// is not loaded.
import type { SceneNode } from '@open-pencil/scene-graph'

import { getOrCreateNodeGuid, type SceneNodeToKiwiContext } from './context'
import type { NodeChange as KiwiNodeChange } from '@open-pencil/kiwi/fig/codec'
import type { GUID } from '@open-pencil/scene-graph/primitives'

interface RawAction {
  transitionNodeID?: GUID
  [field: string]: unknown
}
interface RawInteraction {
  actions?: RawAction[]
  [field: string]: unknown
}

function spelled(guid: GUID | undefined): string | null {
  return guid ? `${guid.sessionID}:${guid.localID}` : null
}

export function remapPrototypeInteractions(
  context: SceneNodeToKiwiContext,
  node: SceneNode,
  nc: KiwiNodeChange,
  localIdCounter: { value: number }
): void {
  const interactions = (nc as { prototypeInteractions?: RawInteraction[] }).prototypeInteractions
  if (!Array.isArray(interactions)) return
  let bySource: Map<string, string> | undefined
  const find = (guid: GUID | undefined): string | undefined => {
    const id = spelled(guid)
    if (!id) return undefined
    bySource ??= new Map(
      [...context.graph.getAllNodes()].flatMap((other): Array<[string, string]> =>
        other.source.id ? [[other.source.id, other.id]] : []
      )
    )
    return bySource.get(id) ?? (context.graph.getNode(id) ? id : undefined)
  }
  void node
  ;(nc as { prototypeInteractions?: RawInteraction[] }).prototypeInteractions = interactions.map(
    (interaction) => ({
      ...interaction,
      actions: interaction.actions?.map((action) => {
        const targetId = find(action.transitionNodeID)
        const guid = targetId ? getOrCreateNodeGuid(context, targetId, localIdCounter) : undefined
        return guid ? { ...action, transitionNodeID: guid } : action
      })
    })
  )
}
