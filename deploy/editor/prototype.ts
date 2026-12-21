// Prototype links for LGTM Studio's OpenPencil build: an interaction on a layer (on click, go to
// that frame, with this transition). The links live in the layer's raw `.fig` fields, in the shape
// Figma writes them (`prototypeInteractions`), so a file made in Figma shows its links here and
// keeps every field this module does not read. A link names its destination by a GUID that spells
// the destination layer; saving a file rewrites it to the GUID the destination is saved with.
//
// A link to a layer read from a file names it by the GUID the file gave it. A link to a layer made
// here names it by the layer's ID and carries `lgtmLocalTarget`, so the two kinds of name are never
// mixed up: a GUID from a file never finds a layer by ID, and an ID never finds a layer by GUID.
import type { SceneGraph } from './graph'
import { generateId } from './ids'
import type { SceneNode } from './types'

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

export interface PrototypeGuid {
  sessionID: number
  localID: number
}
type Guid = PrototypeGuid

/** Marks an action whose destination is named by a layer ID, not by a GUID read from a file. */
export const LOCAL_TARGET = 'lgtmLocalTarget'

export interface PrototypeRawAction {
  transitionNodeID?: Guid
  transitionType?: string
  transitionDuration?: number
  easingType?: string
  connectionType?: string
  navigationType?: string
  conditionalActions?: Array<{ actions?: PrototypeRawAction[]; [field: string]: unknown }>
  [field: string]: unknown
}
type RawAction = PrototypeRawAction

export interface PrototypeRawInteraction {
  id?: Guid
  event?: { interactionType?: string; transitionTimeout?: number; [field: string]: unknown }
  actions?: RawAction[]
  isDeleted?: boolean
  [field: string]: unknown
}
type RawInteraction = PrototypeRawInteraction

/** One action of one interaction on a layer, as the tools and the editor read it. */
export interface PrototypeLink {
  /** The interaction's ID, which names the link to the tools. */
  id: string
  /** Which of the interaction's actions this is. */
  action: number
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
  /** The action of that interaction to change; the first one this module edits when omitted. */
  action?: number
}

const GUID_PATTERN = /^(\d+):(\d+)$/
const UNSET = 0xffffffff
const EDITABLE_CONNECTIONS = new Set(['INTERNAL_NODE', 'BACK', 'CLOSE'])

export function prototypeGuidOf(id: string): Guid | null {
  const match = GUID_PATTERN.exec(id)
  if (!match) return null
  return { sessionID: Number(match[1]), localID: Number(match[2]) }
}
const guidOf = prototypeGuidOf

export function spellPrototypeGuid(guid: Guid | undefined): string | null {
  return guid && !(guid.sessionID === UNSET && guid.localID === UNSET)
    ? `${guid.sessionID}:${guid.localID}`
    : null
}
const spell = spellPrototypeGuid

/** The links this module reads and edits: to a layer of the document, back, or close. */
function isLinkAction(action: RawAction): boolean {
  return !action.connectionType || EDITABLE_CONNECTIONS.has(action.connectionType)
}

export function rawPrototypeInteractions(node: SceneNode): RawInteraction[] {
  const value = node.source.fig.rawNodeFields.prototypeInteractions
  return Array.isArray(value) ? (value as RawInteraction[]) : []
}
const rawInteractions = rawPrototypeInteractions

function writeRaw(graph: SceneGraph, node: SceneNode, field: string, value: unknown): void {
  const rawNodeFields = { ...node.source.fig.rawNodeFields }
  if (value === undefined) delete rawNodeFields[field]
  else rawNodeFields[field] = value
  graph.updateNode(node.id, {
    source: { ...node.source, fig: { ...node.source.fig, rawNodeFields } }
  })
}

interface SourceIndex {
  ids: Map<string, string>
  size: number
  dirty: boolean
}
const sourceIndexes = new WeakMap<SceneGraph, SourceIndex>()

/**
 * The layer each GUID read from a file names, kept per document and rebuilt only when layers are
 * added, removed or given another source, so a link is found without walking the document. When
 * two layers hold one GUID, as a paste can leave them, the one made first is the one it names.
 */
function sourceIndex(graph: SceneGraph): Map<string, string> {
  let entry = sourceIndexes.get(graph)
  if (!entry) {
    const created: SourceIndex = { ids: new Map(), size: -1, dirty: true }
    const invalidate = (): void => {
      created.dirty = true
    }
    graph.onNodeEvents({
      created: invalidate,
      deleted: invalidate,
      updated: (_id, changes) => {
        if ('source' in changes) invalidate()
      }
    })
    sourceIndexes.set(graph, created)
    entry = created
  }
  if (entry.dirty || entry.size !== graph.nodes.size) {
    entry.ids.clear()
    for (const node of graph.nodes.values()) {
      if (node.source.id && !entry.ids.has(node.source.id)) entry.ids.set(node.source.id, node.id)
    }
    entry.size = graph.nodes.size
    entry.dirty = false
  }
  return entry.ids
}

/** The layer a GUID read from a file names, or null when the document holds none. */
export function prototypeSourceOwner(graph: SceneGraph, id: string): SceneNode | null {
  const found = sourceIndex(graph).get(id)
  const node = found ? graph.getNode(found) : undefined
  if (node?.source.id === id) return node
  if (!found) return null
  // The index went stale under a write that raised no event; rebuild it once.
  const entry = sourceIndexes.get(graph)
  if (entry) entry.dirty = true
  const again = sourceIndex(graph).get(id)
  return again ? (graph.getNode(again) ?? null) : null
}

/**
 * The layer an action goes to. A GUID read from a file finds the layer read with it, or, when
 * saving into an archive, the layer that owns that record; it never finds a layer by ID, so a
 * deleted destination stays missing. A link made here finds its layer by ID only.
 */
export function prototypeDestination(
  graph: SceneGraph,
  action: RawAction,
  recordOwners?: ReadonlyMap<string, string>
): SceneNode | null {
  const id = spell(action.transitionNodeID)
  if (!id) return null
  if (action[LOCAL_TARGET] === true) return graph.getNode(id) ?? null
  const owned = recordOwners?.get(id)
  const owner = owned ? graph.getNode(owned) : undefined
  return owner ?? prototypeSourceOwner(graph, id)
}

/** A layer that sits inside an instance; its links are not saved with the file. */
function instanceAround(graph: SceneGraph, node: SceneNode): SceneNode | null {
  let id = node.parentId
  while (id) {
    const parent = graph.getNode(id)
    if (!parent) return null
    if (parent.type === 'INSTANCE') return parent
    id = parent.parentId
  }
  return null
}

/** How a link made now names `node`: by its file GUID when it is the layer that GUID names, else by its ID. */
function destinationName(graph: SceneGraph, node: SceneNode): { guid: Guid; local: boolean } {
  const imported = node.source.id ? guidOf(node.source.id) : null
  if (imported && node.source.id && prototypeSourceOwner(graph, node.source.id)?.id === node.id) {
    return { guid: imported, local: false }
  }
  const guid = guidOf(node.id)
  if (!guid) {
    throw new Error(
      `Layer "${node.id}" has an ID that a .fig file cannot name, so it cannot be a link destination`
    )
  }
  return { guid, local: true }
}

function toKiwiTransition(transition: PrototypeTransition): string {
  return transition === 'INSTANT' ? 'INSTANT_TRANSITION' : transition
}

function fromKiwiTransition(transition: string | undefined): string {
  return !transition || transition === 'INSTANT_TRANSITION' ? 'INSTANT' : transition
}

function navigationOf(action: RawAction): PrototypeNavigation {
  if (action.connectionType === 'BACK' || action.connectionType === 'CLOSE') {
    return action.connectionType
  }
  return (action.navigationType as PrototypeNavigation | undefined) ?? 'NAVIGATE'
}

/** Every link on `rootId` and the layers inside it, in document order. */
export function listPrototypeLinks(graph: SceneGraph, rootId: string): PrototypeLink[] {
  const links: PrototypeLink[] = []
  const visit = (node: SceneNode): void => {
    for (const interaction of rawInteractions(node)) {
      if (interaction.isDeleted) continue
      ;(interaction.actions ?? []).forEach((action, index) => {
        if (!isLinkAction(action)) return
        const navigation = navigationOf(action)
        const noDestination = navigation === 'BACK' || navigation === 'CLOSE'
        const destination = noDestination ? null : prototypeDestination(graph, action)
        links.push({
          id: spell(interaction.id) ?? '',
          action: index,
          nodeId: node.id,
          nodeName: node.name,
          trigger: interaction.event?.interactionType ?? 'ON_CLICK',
          navigation,
          destinationId: destination?.id ?? null,
          destinationName: destination?.name ?? null,
          destinationMissing: !noDestination && destination === null,
          transition: fromKiwiTransition(action.transitionType),
          duration: action.transitionDuration ?? null,
          easing: action.easingType ?? null,
          timeout: interaction.event?.transitionTimeout ?? null
        })
      })
    }
    for (const child of graph.getChildren(node.id)) visit(child)
  }
  const root = graph.getNode(rootId)
  if (root) visit(root)
  return links
}

function describeAction(
  action: RawAction,
  input: PrototypeLinkInput,
  navigation: PrototypeNavigation
): RawAction {
  const next: RawAction = { ...action }
  if (navigation === 'BACK' || navigation === 'CLOSE') {
    next.connectionType = navigation
    delete next.transitionNodeID
    delete next[LOCAL_TARGET]
    delete next.navigationType
  } else {
    next.connectionType = 'INTERNAL_NODE'
    next.navigationType = navigation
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
 * already has for the trigger (ON_CLICK when none is given). A field that is not given stays as
 * the link has it, the trigger, the kind of navigation and the timeout included, and so does
 * every field and action this module does not edit. Returns the link's interaction ID.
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
  const instance = instanceAround(graph, node)
  if (instance) {
    throw new Error(
      `Layer "${node.name}" is inside the instance "${instance.name}", and a .fig file keeps no link for a layer inside an instance. ` +
        'Put the link on the instance or on its component.'
    )
  }
  const interactions = rawInteractions(node).map((item) => structuredClone(item))
  const index = interactions.findIndex((item) =>
    input.linkId
      ? spell(item.id) === input.linkId
      : !item.isDeleted && (item.event?.interactionType ?? 'ON_CLICK') === (input.trigger ?? 'ON_CLICK')
  )
  if (input.linkId && index === -1) {
    throw new Error(`Node "${nodeId}" has no link "${input.linkId}"`)
  }
  const existing: RawInteraction | undefined = interactions[index]
  const actions = [...(existing?.actions ?? [])]
  let actionIndex = input.action
  if (actionIndex !== undefined) {
    const chosen = actions[actionIndex]
    if (!chosen) throw new Error(`Link "${input.linkId ?? ''}" has no action ${actionIndex}`)
    if (!isLinkAction(chosen)) {
      throw new Error(
        `Action ${actionIndex} of the link does something other than go to a frame, so it is not edited here`
      )
    }
  } else {
    const first = actions.findIndex(isLinkAction)
    // An interaction that holds only other actions, such as opening a URL, gets this one added.
    actionIndex = first === -1 ? actions.length : first
  }
  const existingAction: RawAction | undefined = actions[actionIndex]
  const navigation = input.navigation ?? (existingAction ? navigationOf(existingAction) : 'NAVIGATE')
  const trigger = input.trigger ?? existing?.event?.interactionType ?? 'ON_CLICK'

  let destination: { guid: Guid; local: boolean } | undefined
  if (navigation !== 'BACK' && navigation !== 'CLOSE') {
    if (input.destinationId) {
      const target = graph.getNode(input.destinationId)
      if (!target) throw new Error(`Destination "${input.destinationId}" not found`)
      if (!['FRAME', 'COMPONENT', 'COMPONENT_SET', 'SECTION', 'INSTANCE'].includes(target.type)) {
        throw new Error(`Destination "${target.name}" is a ${target.type}, not a frame`)
      }
      const around = instanceAround(graph, target)
      if (around) {
        throw new Error(
          `Destination "${target.name}" is inside the instance "${around.name}", which a .fig file cannot name`
        )
      }
      const parent = target.parentId ? graph.getNode(target.parentId) : undefined
      if (navigation === 'NAVIGATE' && parent?.type !== 'CANVAS') {
        throw new Error(
          `Destination "${target.name}" is inside another layer; NAVIGATE goes to a top-level frame`
        )
      }
      destination = destinationName(graph, target)
    } else if (existingAction?.transitionNodeID) {
      destination = {
        guid: existingAction.transitionNodeID,
        local: existingAction[LOCAL_TARGET] === true
      }
    }
    if (!destination) throw new Error('A link needs a destination frame')
  }
  const described = describeAction(
    {
      ...existingAction,
      ...(destination ? { transitionNodeID: destination.guid } : {})
    },
    input,
    navigation
  )
  if (destination) {
    if (destination.local) described[LOCAL_TARGET] = true
    else delete described[LOCAL_TARGET]
  }
  actions[actionIndex] = described

  const event: NonNullable<RawInteraction['event']> = {
    ...existing?.event,
    interactionType: trigger
  }
  if (trigger === 'AFTER_TIMEOUT') {
    if (input.timeout !== undefined) event.transitionTimeout = input.timeout
    else event.transitionTimeout ??= 0.8
  } else {
    delete event.transitionTimeout
  }
  const interaction: RawInteraction = {
    ...existing,
    id: existing?.id ?? guidOf(generateId()) ?? undefined,
    event,
    actions,
    isDeleted: false
  }
  if (index === -1) interactions.push(interaction)
  else interactions[index] = interaction
  writeRaw(graph, node, 'prototypeInteractions', interactions)
  return spell(interaction.id) ?? ''
}

/**
 * Removes links from a layer: one action of one interaction (`linkId` with `action`), every link
 * of an interaction (`linkId`), those of a trigger, or all of them. Actions that do something
 * other than go to a frame stay, and so does an interaction that still holds one. Returns the
 * number of actions removed.
 */
export function removePrototypeLinks(
  graph: SceneGraph,
  nodeId: string,
  which: { linkId?: string; trigger?: string; action?: number } = {}
): number {
  const node = graph.getNode(nodeId)
  if (!node) throw new Error(`Node "${nodeId}" not found`)
  if (which.action !== undefined && !which.linkId) {
    throw new Error('Removing one action needs the link it belongs to')
  }
  let removed = 0
  const kept: RawInteraction[] = []
  for (const item of rawInteractions(node)) {
    const selected = which.linkId
      ? spell(item.id) === which.linkId
      : which.trigger
        ? (item.event?.interactionType ?? 'ON_CLICK') === which.trigger
        : true
    if (!selected) {
      kept.push(item)
      continue
    }
    const left = (item.actions ?? []).filter((action, index) => {
      const goes = isLinkAction(action) && (which.action === undefined || which.action === index)
      if (goes) removed += 1
      return !goes
    })
    if (left.length === (item.actions ?? []).length) {
      kept.push(item)
    } else if (left.length > 0) {
      kept.push({ ...item, actions: left })
    }
  }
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
  return graph.getChildren(pageId).flatMap((node) => {
    const name = flowStartOf(node)
    return name === null ? [] : [{ id: node.id, frame: node.name, name }]
  })
}

/** Every action under `actions`, the conditional ones too. */
export function mapPrototypeActions(
  actions: readonly RawAction[] | undefined,
  map: (action: RawAction) => RawAction
): RawAction[] | undefined {
  return actions?.map((action) => {
    const mapped = map(action)
    if (!mapped.conditionalActions) return mapped
    return {
      ...mapped,
      conditionalActions: mapped.conditionalActions.map((branch) => ({
        ...branch,
        actions: mapPrototypeActions(branch.actions, map)
      }))
    }
  })
}

/**
 * Copies of layers, as `mappedIds` maps each layer to its copy, take new interaction IDs, and a
 * link to a layer that was copied with them goes to its copy, as Figma's duplicate does.
 */
export function remapCopiedPrototypeLinks(
  graph: SceneGraph,
  mappedIds: ReadonlyMap<string, string>
): void {
  for (const copyId of mappedIds.values()) {
    const copy = graph.getNode(copyId)
    if (!copy) continue
    const interactions = rawInteractions(copy)
    if (interactions.length === 0) continue
    const retarget = (action: RawAction): RawAction => {
      const id = spell(action.transitionNodeID)
      if (!id) return action
      const named =
        action[LOCAL_TARGET] === true ? graph.getNode(id) : prototypeSourceOwner(graph, id)
      const copied = named ? mappedIds.get(named.id) : undefined
      const guid = copied ? guidOf(copied) : null
      return guid ? { ...action, transitionNodeID: guid, [LOCAL_TARGET]: true } : action
    }
    writeRaw(
      graph,
      copy,
      'prototypeInteractions',
      interactions.map((item) => ({
        ...structuredClone(item),
        id: guidOf(generateId()) ?? item.id,
        actions: mapPrototypeActions(structuredClone(item.actions), retarget)
      }))
    )
  }
}
