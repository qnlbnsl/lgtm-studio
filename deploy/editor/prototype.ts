// Prototype links for LGTM Studio's OpenPencil build: an interaction on a layer (on click, go to
// that frame, with this transition). The links live in the layer's raw `.fig` fields, in the shape
// Figma writes them (`prototypeInteractions`), so a file made in Figma shows its links here and
// keeps every field this module does not read.
//
// Imported actions keep their record GUID until edited. New and transferred actions name the
// exact runtime layer, including nonnumeric clipboard IDs. Only the exporter chooses file GUIDs.
import { ownsSlotContent } from './slots/frames'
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
  [LOCAL_TARGET]?: string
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

/** Only layers with a record of their own can carry a link or be its destination. */
function hasPrototypeRecord(graph: SceneGraph, node: SceneNode): boolean {
  let parent = node.parentId ? graph.getNode(node.parentId) : undefined
  while (parent) {
    // The nearest boundary decides. A nested instance's slot assignment writes its own
    // content records even when the instance itself is addressed by an override path.
    if (parent.type === 'INSTANCE') return false
    if (ownsSlotContent(graph, parent)) return true
    parent = parent.parentId ? graph.getNode(parent.parentId) : undefined
  }
  return true
}

function requirePrototypeRecord(graph: SceneGraph, node: SceneNode): void {
  // The editor represents its document as a FRAME, including for overlay destinations.
  if (node.id === graph.rootId) throw new Error('A prototype link cannot use the document root')
  if (!hasPrototypeRecord(graph, node)) {
    throw new Error(`Layer "${node.name}" is inside an instance and has no separate record for links`)
  }
}

/** Copies relinquish source IDs before insertion. A generated ID never claims a file record. */
export function prototypeSourceOwner(graph: SceneGraph, id: string): SceneNode | null {
  if (!graph.prototypeOwners) {
    const owners = new Map<string, string>()
    for (const node of graph.nodes.values()) {
      const key = node.source.id
      if (key && (!owners.has(key) || key === node.id)) owners.set(key, node.id)
    }
    graph.prototypeOwners = owners
  }
  const owner = graph.prototypeOwners.get(id)
  const node = owner ? graph.getNode(owner) : undefined
  return node?.source.id === id ? node : null
}

export function prototypeDestination(
  graph: SceneGraph,
  action: RawAction,
  recordOwners?: ReadonlyMap<string, string>
): SceneNode | null {
  const local = action[LOCAL_TARGET]
  let node: SceneNode | null | undefined
  if (local !== undefined) {
    node = graph.getNode(local)
  } else {
    const key = spell(action.transitionNodeID)
    if (!key) return null
    const owner = recordOwners?.get(key)
    node = owner === undefined ? prototypeSourceOwner(graph, key) : graph.getNode(owner)
  }
  return node && hasPrototypeRecord(graph, node) ? node : null
}

/** Reserve even a missing record's number, including references nested in conditional branches. */
export function missingPrototypeGuids(
  graph: SceneGraph,
  owners?: ReadonlyMap<string, string>
): Set<string> {
  const missing = new Set<string>()
  function visit(actions: RawAction[] | undefined): void {
    for (const action of actions ?? []) {
      const key = spell(action.transitionNodeID)
      if (key && !action[LOCAL_TARGET] && !prototypeDestination(graph, action, owners)) {
        missing.add(key)
      }
      for (const branch of action.conditionalActions ?? []) visit(branch.actions)
    }
  }
  for (const node of graph.nodes.values()) {
    for (const interaction of rawInteractions(node)) visit(interaction.actions)
  }
  return missing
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
    const raw = rawInteractions(node)
    const interactions = raw.length && hasPrototypeRecord(graph, node) ? raw : []
    for (const interaction of interactions) {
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
  if (node.type === 'CANVAS') {
    throw new Error('A link goes on a layer, not on a page')
  }
  requirePrototypeRecord(graph, node)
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

  const described = describeAction(existingAction ?? {}, input, navigation)
  if (navigation !== 'BACK' && navigation !== 'CLOSE') {
    if (input.destinationId) {
      const target = graph.getNode(input.destinationId)
      if (!target) throw new Error(`Destination "${input.destinationId}" not found`)
      if (!['FRAME', 'COMPONENT', 'COMPONENT_SET', 'SECTION', 'INSTANCE'].includes(target.type)) {
        throw new Error(`Destination "${target.name}" is a ${target.type}, not a frame`)
      }
      requirePrototypeRecord(graph, target)
      if (navigation === 'NAVIGATE' && !isScreenRoot(graph, target)) {
        throw new Error(
          `Destination "${target.name}" is inside another layer; NAVIGATE goes to a top-level frame`
        )
      }
      described[LOCAL_TARGET] = target.id
      delete described.transitionNodeID
    } else if (!described[LOCAL_TARGET] && !described.transitionNodeID) {
      throw new Error('A link needs a destination frame')
    }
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
  requirePrototypeRecord(graph, node)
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
  // An absent field inherits the component's interactions. An explicit empty list overrides them.
  if (removed > 0) {
    const value = kept.length || node.type === 'INSTANCE' ? kept : undefined
    writeRaw(graph, node, 'prototypeInteractions', value)
  }
  return removed
}

/** The name of the flow that starts at a frame, or null when it starts none. */
export function flowStartOf(node: SceneNode): string | null {
  const point = node.source.fig.rawNodeFields.prototypeStartingPoint as
    | { name?: string }
    | undefined
  return point ? (point.name ?? '') : null
}

// A section groups states on the canvas. A frame inside another frame
// still belongs to that screen and cannot serve as a navigation target.
function isScreenRoot(graph: SceneGraph, node: SceneNode): boolean {
  const parent = node.parentId ? graph.getNode(node.parentId) : undefined
  if (parent?.type === 'CANVAS') return true
  if (node.type !== 'FRAME' || parent?.type !== 'SECTION' || !parent.parentId) return false
  return graph.getNode(parent.parentId)?.type === 'CANVAS'
}

/** Makes a top-level frame the start of a flow, as Figma's flow starting point does; null clears it. */
export function setFlowStart(graph: SceneGraph, frameId: string, name: string | null): void {
  const node = graph.getNode(frameId)
  if (!node) throw new Error(`Node "${frameId}" not found`)
  if (node.type !== 'FRAME' || !isScreenRoot(graph, node)) {
    throw new Error(`Node "${node.name}" is not a top-level frame`)
  }
  if (name === null) {
    writeRaw(graph, node, 'prototypeStartingPoint', undefined)
    return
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
    const name = node.type === 'FRAME' ? flowStartOf(node) : null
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

type Destination = string | Guid

function reference(destination: Destination | null): RawAction {
  return typeof destination === 'string'
    ? { [LOCAL_TARGET]: destination }
    : { transitionNodeID: destination ?? { sessionID: UNSET, localID: UNSET } }
}

/** Every reference is resolved in the source document before a copy enters another namespace. */
function copyInteractions(
  interactions: RawInteraction[],
  target: (action: RawAction) => RawAction,
  freshIds: boolean
): RawInteraction[] {
  return interactions.map((item) => ({
    ...item,
    ...(freshIds ? { id: guidOf(generateId()) ?? item.id } : {}),
    actions: mapPrototypeActions(item.actions, (action) => {
      if (!action[LOCAL_TARGET] && !action.transitionNodeID) return action
      const { [LOCAL_TARGET]: _local, transitionNodeID: _record, ...rest } = action
      return { ...rest, ...target(action) }
    })
  }))
}

/** Duplicate resolves across the entire selection. Clipboard snapshots already hold exact IDs. */
export function remapCopiedPrototypeLinks(
  graph: SceneGraph,
  mappedIds: ReadonlyMap<string, string>,
  snapshot = false
): void {
  for (const [originalId, copyId] of mappedIds) {
    const copy = graph.getNode(copyId)
    if (!copy) continue
    // Duplicate creates a bare instance for a main component. Make its inherited actions
    // explicit now, while the full selection map is available and before undo captures it.
    const original = !snapshot && copy.type === 'INSTANCE' && copy.componentId === originalId
      ? graph.getNode(originalId)
      : undefined
    const actions = original?.type === 'COMPONENT'
      ? structuredClone(rawInteractions(original))
      : rawInteractions(copy)
    if (!actions.length) continue
    const interactions = hasPrototypeRecord(graph, copy)
      ? copyInteractions(actions, (action) => {
          if (snapshot) {
            const local = action[LOCAL_TARGET]
            const mapped = local ? mappedIds.get(local) : undefined
            return reference(mapped ?? clipboardTarget(graph, action))
          }
          const destination = prototypeDestination(graph, action)
          return reference(destination
            ? mappedIds.get(destination.id) ?? destination.id
            : action.transitionNodeID ?? null)
        }, true)
      : undefined
    writeRaw(graph, copy, 'prototypeInteractions', interactions)
  }
}

// A private clipboard GUID can refer to a live layer or to a record on an unloaded page.
// Only the originating graph can recover either identity, even across identical file GUIDs.
const clipboardReferences = new WeakMap<SceneGraph, {
  byDestination: Map<string, Guid>
  byGuid: Map<string, Destination>
}>()

function clipboardGuid(graph: SceneGraph, destination: Destination): Guid {
  let refs = clipboardReferences.get(graph)
  if (!refs) {
    refs = { byDestination: new Map(), byGuid: new Map() }
    clipboardReferences.set(graph, refs)
  }
  const id = typeof destination === 'string' ? `layer:${destination}` : `record:${spell(destination)}`
  const existing = refs.byDestination.get(id)
  if (existing) return existing
  let key = generateId()
  while (prototypeSourceOwner(graph, key) || graph.getNode(key)) key = generateId()
  const guid = guidOf(key)!
  refs.byDestination.set(id, guid)
  refs.byGuid.set(key, destination)
  return guid
}

function clipboardTarget(graph: SceneGraph, action: RawAction): Destination | null {
  const key = spell(action.transitionNodeID)
  return key ? clipboardReferences.get(graph)?.byGuid.get(key) ?? null : null
}

/** The snapshot is a deep copy. Resolve links while the full document is still available. */
export function capturePrototypeLinks(graph: SceneGraph, copies: SceneNode[]): void {
  const included = new Set(copies.map((node) => node.id))
  for (const copy of copies) {
    const raw = copy.source.fig.rawNodeFields
    if (!hasPrototypeRecord(graph, copy)) {
      delete raw.prototypeInteractions
      delete raw.prototypeStartingPoint
    } else if (rawInteractions(copy).length) {
      raw.prototypeInteractions = copyInteractions(rawInteractions(copy), (action) => {
        const node = prototypeDestination(graph, action)
        if (!node) {
          const record = action.transitionNodeID
          return reference(!action[LOCAL_TARGET] && record && spell(record)
            ? clipboardGuid(graph, record)
            : null)
        }
        // A component and its children may be in the snapshot but reused during paste.
        // Prefer a real copy. The private reference also names the retained original.
        return {
          transitionNodeID: clipboardGuid(graph, node.id),
          ...(included.has(node.id) ? { [LOCAL_TARGET]: node.id } : {})
        }
      }, false)
    }
  }
}

/** A system paste has its own record namespace, even when its GUIDs also exist in the target. */
export function transferPrototypeLinks(
  source: SceneGraph,
  target: SceneGraph,
  node: SceneNode,
  props: Partial<SceneNode>,
  ids: ReadonlyMap<string, string>
): void {
  if (!props.source || node.sharedStyleType !== null) return
  props.source.id = null
  props.source.orderKey = null
  const raw = props.source.fig.rawNodeFields
  if (!hasPrototypeRecord(source, node)) {
    delete raw.prototypeInteractions
    delete raw.prototypeStartingPoint
  } else if (rawInteractions(node).length) {
    raw.prototypeInteractions = copyInteractions(rawInteractions(node), (action) => {
      const destination = prototypeDestination(source, action)
      return reference(destination ? ids.get(destination.id) ?? null : clipboardTarget(target, action))
    }, true)
  }
}
