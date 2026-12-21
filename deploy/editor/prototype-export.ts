// Saving prototype links: a link names its destination by the GUID the destination was read with,
// or, for a link made here, by the destination's ID. On saving, each becomes the GUID the
// destination layer is written under, found from the layer itself, so the saved file names the
// layer the editor showed. A GUID read from a file that names no layer here, a layer that is not
// loaded, keeps its GUID. A link made here to a layer that is gone names nothing.
import {
  LOCAL_TARGET,
  mapPrototypeActions,
  prototypeDestination,
  type PrototypeRawAction,
  type PrototypeRawInteraction
} from '@open-pencil/scene-graph'
import type { SceneNode } from '@open-pencil/scene-graph'
import { UNSET_GUID } from '@open-pencil/kiwi/fig/guid'
import type { NodeChange as KiwiNodeChange } from '@open-pencil/kiwi/fig/codec'

import { getOrCreateNodeGuid, type SceneNodeToKiwiContext } from './context'

export function remapPrototypeInteractions(
  context: SceneNodeToKiwiContext,
  _node: SceneNode,
  nc: KiwiNodeChange,
  localIdCounter: { value: number }
): void {
  const interactions = (nc as { prototypeInteractions?: PrototypeRawInteraction[] })
    .prototypeInteractions
  if (!Array.isArray(interactions)) return
  const remap = (action: PrototypeRawAction): PrototypeRawAction => {
    const { [LOCAL_TARGET]: local, ...rest } = action
    if (!local && !action.transitionNodeID) return rest
    const destination = prototypeDestination(context.graph, action, context.recordOwners)
    const guid = destination
      ? getOrCreateNodeGuid(context, destination.id, localIdCounter)
      : undefined
    if (guid) return { ...rest, transitionNodeID: guid }
    return local ? { ...rest, transitionNodeID: { ...UNSET_GUID } } : rest
  }
  ;(nc as { prototypeInteractions?: PrototypeRawInteraction[] }).prototypeInteractions =
    interactions.map((interaction) => ({
      ...interaction,
      actions: mapPrototypeActions(interaction.actions, remap)
    }))
}
