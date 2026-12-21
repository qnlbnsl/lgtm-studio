// Prototype links for LGTM Studio's OpenPencil build: an interaction on a layer (on click, go to
// that frame, with this transition). The links live in the layer's raw `.fig` fields, in the shape
// Figma writes them (`prototypeInteractions`), so a file made in Figma shows its links here and
// keeps every field this module does not read. A link names its destination by a GUID that spells
// the destination layer's ID; saving a file rewrites it to the GUID the destination is saved with.
import { generateId } from '@open-pencil/scene-graph'
import type { SceneGraph, SceneNode } from '@open-pencil/scene-graph'

export const PROTOTYPE_TRIGGERS = [
  'ON_CLICK',
  'ON_PRESS',
  'ON_HOVER',
  'MOUSE_ENTER',
  'MOUSE_LEAVE',
  'MOUSE_DOWN',
  'MOUSE_UP',
  'AFTER_TIMEOUT'
] as const
export type PrototypeTrigger = (typeof PROTOTYPE_TRIGGERS)[number]

/** What the link does; BACK and CLOSE name no destination. */
export const PROTOTYPE_NAVIGATIONS = [
  'NAVIGATE',
  'OVERLAY',
  'SWAP',
  'SCROLL_TO',
  'BACK',
  'CLOSE'
] as const
export type PrototypeNavigation = (typeof PROTOTYPE_NAVIGATIONS)[number]

export const PROTOTYPE_TRANSITIONS = [
  'INSTANT',
  'DISSOLVE',
  'SMART_ANIMATE',
  'SLIDE_FROM_LEFT',
  'SLIDE_FROM_RIGHT',
  'SLIDE_FROM_TOP',
  'SLIDE_FROM_BOTTOM',
  'PUSH_FROM_LEFT',
  'PUSH_FROM_RIGHT',
  'PUSH_FROM_TOP',
  'PUSH_FROM_BOTTOM',
  'MOVE_FROM_LEFT',
  'MOVE_FROM_RIGHT',
  'MOVE_FROM_TOP',
  'MOVE_FROM_BOTTOM'
] as const
export type PrototypeTransition = (typeof PROTOTYPE_TRANSITIONS)[number]

export const PROTOTYPE_EASINGS = [
  'LINEAR',
  'IN_CUBIC',
  'OUT_CUBIC',
  'INOUT_CUBIC',
  'IN_BACK_CUBIC',
  'OUT_BACK_CUBIC',
  'INOUT_BACK_CUBIC',
  'GENTLE_SPRING'
] as const
export type PrototypeEasing = (typeof PROTOTYPE_EASINGS)[number]

interface Guid {
  sessionID: number
  localID: number
}

interface RawAction {
  transitionNodeID?: Guid
  transitionType?: string
  transitionDuration?: number
  easingType?: string
  connectionType?: string
  navigationType?: string
  [field: string]: unknown
}

interface RawInteraction {
  id?: Guid
  event?: { interactionType?: string; transitionTimeout?: number; [field: string]: unknown }
  actions?: RawAction[]
  isDeleted?: boolean
  [field: string]: unknown
}

/** One action of one interaction on a layer, as the tools and the editor read it. */
export interface PrototypeLink {
  /** The interaction's ID, which names the link to the tools. */
  id: string
  /** The layer the link is on. */
  nodeId: string
  nodeName: string
  trigger: string
  navigation: string
  /** The layer the link goes to, or null for BACK, CLOSE and a destination that is gone. */
  destinationId: string | null
  destinationName: string | null
  /** True when the link names a destination that is not in the document. */
  destinationMissing: boolean
  transition: string
  duration: number | null
  easing: string | null
  timeout: number | null
}

export interface PrototypeLinkInput {
  trigger?: PrototypeTrigger
  navigation?: PrototypeNavigation
  /** The destination layer; not used by BACK and CLOSE. */
  destinationId?: string
  transition?: PrototypeTransition
  duration?: number
  easing?: PrototypeEasing
  /** Seconds before AFTER_TIMEOUT fires. */
  timeout?: number
  /** The interaction to change, from `listPrototypeLinks`. */
  linkId?: string
}

const GUID_PATTERN = /^(\d+):(\d+)$/

function guidOf(id: string): Guid | null {
  const match = GUID_PATTERN.exec(id)
  if (!match) return null
  return { sessionID: Number(match[1]), localID: Number(match[2]) }
}

function spell(guid: Guid | undefined): string | null {
  return guid ? `${guid.sessionID}:${guid.localID}` : null
}

function rawInteractions(node: SceneNode): RawInteraction[] {
  const value = node.source.fig.rawNodeFields.prototypeInteractions
  return Array.isArray(value) ? (value as RawInteraction[]) : []
}

function writeRaw(graph: SceneGraph, node: SceneNode, field: string, value: unknown): void {
  const rawNodeFields = { ...node.source.fig.rawNodeFields }
  if (value === undefined) delete rawNodeFields[field]
  else rawNodeFields[field] = value
  graph.updateNode(node.id, {
    source: { ...node.source, fig: { ...node.source.fig, rawNodeFields } }
  })
}

/**
 * The layer a GUID names. A layer read from a file is named by the GUID it was read with, and a
 * layer made here by its ID, so both are looked for; the scan for the first is made before the
 * lookup of the second, since a file's GUID can spell an ID this document gave to another layer.
 */
export function prototypeTarget(graph: SceneGraph, guid: Guid | undefined): SceneNode | null {
  const id = spell(guid)
  if (!id) return null
  for (const node of graph.getAllNodes()) if (node.source.id === id) return node
  return graph.getNode(id) ?? null
}

/** The GUID a link to `node` stores: the one it was read with, or else one spelling its ID. */
function targetGuid(node: SceneNode): Guid {
  const guid = guidOf(node.source.id ?? node.id)
  if (!guid) {
    throw new Error(
      `Layer "${node.id}" has an ID that a .fig file cannot name, so it cannot be a link destination`
    )
  }
  return guid
}

function toKiwiTransition(transition: PrototypeTransition): string {
  return transition === 'INSTANT' ? 'INSTANT_TRANSITION' : transition
}

function fromKiwiTransition(transition: string | undefined): string {
  return !transition || transition === 'INSTANT_TRANSITION' ? 'INSTANT' : transition
}

function navigationOf(action: RawAction): string {
  if (action.connectionType === 'BACK' || action.connectionType === 'CLOSE') {
    return action.connectionType
  }
  return action.navigationType ?? 'NAVIGATE'
}

/** Every link on `rootId` and the layers inside it, in document order. */
export function listPrototypeLinks(graph: SceneGraph, rootId: string): PrototypeLink[] {
  const links: PrototypeLink[] = []
  const visit = (node: SceneNode): void => {
    for (const interaction of rawInteractions(node)) {
      if (interaction.isDeleted) continue
      for (const action of interaction.actions ?? []) {
        if (action.connectionType && !['INTERNAL_NODE', 'BACK', 'CLOSE'].includes(action.connectionType)) {
          continue
        }
        const navigation = navigationOf(action)
        const destination =
          navigation === 'BACK' || navigation === 'CLOSE'
            ? null
            : prototypeTarget(graph, action.transitionNodeID)
        links.push({
          id: spell(interaction.id) ?? '',
          nodeId: node.id,
          nodeName: node.name,
          trigger: interaction.event?.interactionType ?? 'ON_CLICK',
          navigation,
          destinationId: destination?.id ?? null,
          destinationName: destination?.name ?? null,
          destinationMissing:
            navigation !== 'BACK' && navigation !== 'CLOSE' && destination === null,
          transition: fromKiwiTransition(action.transitionType),
          duration: action.transitionDuration ?? null,
          easing: action.easingType ?? null,
          timeout: interaction.event?.transitionTimeout ?? null
        })
      }
    }
    for (const child of graph.getChildren(node.id)) visit(child)
  }
  const root = graph.getNode(rootId)
  if (root) visit(root)
  return links
}

function describeAction(action: RawAction, input: PrototypeLinkInput): RawAction {
  const navigation = input.navigation ?? (action.navigationType as PrototypeNavigation | undefined)
  const next: RawAction = { ...action }
  if (navigation === 'BACK' || navigation === 'CLOSE') {
    next.connectionType = navigation
    delete next.transitionNodeID
  } else {
    next.connectionType = 'INTERNAL_NODE'
    next.navigationType = navigation ?? 'NAVIGATE'
  }
  if (input.transition) next.transitionType = toKiwiTransition(input.transition)
  else next.transitionType ??= 'INSTANT_TRANSITION'
  if (input.duration !== undefined) next.transitionDuration = input.duration
  if (input.easing) next.easingType = input.easing
  else if (next.transitionType !== 'INSTANT_TRANSITION') next.easingType ??= 'OUT_CUBIC'
  if (next.transitionType !== 'INSTANT_TRANSITION') next.transitionDuration ??= 0.3
  return next
}

/**
 * Makes a link on `nodeId`, or changes one: the link named by `linkId`, else the one the layer
 * already has for the same trigger. Fields of the link that are not given stay as they were,
 * including the ones this module does not read. Returns the link's interaction ID.
 */
export function setPrototypeLink(
  graph: SceneGraph,
  nodeId: string,
  input: PrototypeLinkInput
): string {
  const node = graph.getNode(nodeId)
  if (!node) throw new Error(`Node "${nodeId}" not found`)
  if (node.type === 'CANVAS' || node.type === 'DOCUMENT') {
    throw new Error('A link goes on a layer, not on a page')
  }
  const navigation = input.navigation ?? 'NAVIGATE'
  const needsDestination = navigation !== 'BACK' && navigation !== 'CLOSE'
  const interactions = rawInteractions(node).map((item) => structuredClone(item))
  const trigger = input.trigger ?? 'ON_CLICK'
  const index = interactions.findIndex((item) =>
    input.linkId
      ? spell(item.id) === input.linkId
      : !item.isDeleted && (item.event?.interactionType ?? 'ON_CLICK') === trigger
  )
  if (input.linkId && index === -1) {
    throw new Error(`Node "${nodeId}" has no link "${input.linkId}"`)
  }
  const existing: RawInteraction | undefined = interactions[index]
  const existingAction = existing?.actions?.[0]
  let destination: Guid | undefined
  if (needsDestination) {
    if (input.destinationId) {
      const target = graph.getNode(input.destinationId)
      if (!target) throw new Error(`Destination "${input.destinationId}" not found`)
      if (!['FRAME', 'COMPONENT', 'COMPONENT_SET', 'SECTION', 'INSTANCE'].includes(target.type)) {
        throw new Error(`Destination "${target.name}" is a ${target.type}, not a frame`)
      }
      const parent = target.parentId ? graph.getNode(target.parentId) : undefined
      if (navigation === 'NAVIGATE' && parent?.type !== 'CANVAS') {
        throw new Error(
          `Destination "${target.name}" is inside another layer; NAVIGATE goes to a top-level frame`
        )
      }
      destination = targetGuid(target)
    } else {
      destination = existingAction?.transitionNodeID
    }
    if (!destination) throw new Error('A link needs a destination frame')
  }
  const action = describeAction(
    { ...existingAction, ...(destination ? { transitionNodeID: destination } : {}) },
    { ...input, navigation }
  )
  const interaction: RawInteraction = {
    ...existing,
    id: existing?.id ?? guidOf(generateId()) ?? undefined,
    event: {
      ...existing?.event,
      interactionType: trigger,
      ...(trigger === 'AFTER_TIMEOUT' ? { transitionTimeout: input.timeout ?? 0.8 } : {})
    },
    actions: [action, ...(existing?.actions?.slice(1) ?? [])],
    isDeleted: false
  }
  if (index === -1) interactions.push(interaction)
  else interactions[index] = interaction
  writeRaw(graph, node, 'prototypeInteractions', interactions)
  return spell(interaction.id) ?? ''
}

/** Removes the link `linkId`, the links for `trigger`, or every link of the layer. Returns the count. */
export function removePrototypeLinks(
  graph: SceneGraph,
  nodeId: string,
  which: { linkId?: string; trigger?: string } = {}
): number {
  const node = graph.getNode(nodeId)
  if (!node) throw new Error(`Node "${nodeId}" not found`)
  const interactions = rawInteractions(node)
  const kept = interactions.filter((item) => {
    if (which.linkId) return spell(item.id) !== which.linkId
    if (which.trigger) return (item.event?.interactionType ?? 'ON_CLICK') !== which.trigger
    return false
  })
  const removed = interactions.length - kept.length
  if (removed > 0) writeRaw(graph, node, 'prototypeInteractions', kept.length ? kept : undefined)
  return removed
}

/** The name of the flow that starts at a frame, or null when it starts none. */
export function flowStartOf(node: SceneNode): string | null {
  const point = node.source.fig.rawNodeFields.prototypeStartingPoint as
    | { name?: string }
    | undefined
  return point ? (point.name ?? '') : null
}

/** Makes a top-level frame the start of a flow, as Figma's flow starting point does; null clears it. */
export function setFlowStart(graph: SceneGraph, frameId: string, name: string | null): void {
  const node = graph.getNode(frameId)
  if (!node) throw new Error(`Node "${frameId}" not found`)
  if (name === null) {
    writeRaw(graph, node, 'prototypeStartingPoint', undefined)
    return
  }
  const parent = node.parentId ? graph.getNode(node.parentId) : undefined
  if (node.type !== 'FRAME' || parent?.type !== 'CANVAS') {
    throw new Error(`Node "${node.name}" is not a top-level frame`)
  }
  const existing = node.source.fig.rawNodeFields.prototypeStartingPoint as object | undefined
  writeRaw(graph, node, 'prototypeStartingPoint', { ...existing, name })
}

/** Every flow starting point on a page, with the frame it is on. */
export function listFlowStarts(
  graph: SceneGraph,
  pageId: string
): Array<{ id: string; frame: string; name: string }> {
  return graph
    .getChildren(pageId)
    .flatMap((node) => {
      const name = flowStartOf(node)
      return name === null ? [] : [{ id: node.id, frame: node.name, name }]
    })
}
