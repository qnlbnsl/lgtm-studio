import * as v from 'valibot'

import {
  PROTOTYPE_EASINGS,
  PROTOTYPE_NAVIGATIONS,
  PROTOTYPE_TRANSITIONS,
  PROTOTYPE_TRIGGERS,
  listFlowStarts,
  listPrototypeLinks,
  removePrototypeLinks,
  setFlowStart,
  setPrototypeLink
} from '@open-pencil/scene-graph'

import { graphOf } from '#core/figma-api/graph'
import { defineTool, nodeIdInputSchema, toolFailure } from '#core/tools/schema'

function guarded<T>(run: () => T): T | ReturnType<typeof toolFailure> {
  try {
    return run()
  } catch (error) {
    return toolFailure(error instanceof Error ? error.message : String(error))
  }
}

export const setPrototypeLinkTool = defineTool({
  name: 'set_prototype_link',
  description:
    'Create or update a prototype link: when the trigger happens on a layer, the prototype goes to a frame. ' +
    'A layer holds one link for each trigger, so a second call with the same trigger changes that link. ' +
    'Fields that are not given stay as the link has them, and so do the actions of the link that do something else, such as opening a URL.',
  execution: { kind: 'sync', mutation: 'document' },
  input: v.strictObject({
    id: v.pipe(v.string(), v.description('ID of the layer the link is on, such as a button')),
    destination: v.optional(
      v.pipe(
        v.string(),
        v.description(
          'ID of the screen frame on a page or in a page section to go to; required for a new link, not used by BACK and CLOSE'
        )
      )
    ),
    trigger: v.optional(
      v.pipe(v.picklist(PROTOTYPE_TRIGGERS), v.description('What starts the link; ON_CLICK by default'))
    ),
    navigation: v.optional(
      v.pipe(
        v.picklist(PROTOTYPE_NAVIGATIONS),
        v.description('NAVIGATE (default), OVERLAY, SWAP, SCROLL_TO, BACK or CLOSE')
      )
    ),
    transition: v.optional(
      v.pipe(v.picklist(PROTOTYPE_TRANSITIONS), v.description('Animation; INSTANT by default'))
    ),
    duration: v.optional(v.pipe(v.number(), v.description('Transition seconds; 0.3 by default'))),
    easing: v.optional(v.pipe(v.picklist(PROTOTYPE_EASINGS), v.description('Transition easing'))),
    timeout: v.optional(
      v.pipe(v.number(), v.description('Seconds before an AFTER_TIMEOUT trigger fires'))
    ),
    link: v.optional(
      v.pipe(v.string(), v.description('ID of the link to change, from list_prototype_links'))
    ),
    action: v.optional(
      v.pipe(
        v.number(),
        v.description('Which action of that link to change, from list_prototype_links')
      )
    )
  }),
  execute: (figma, args) =>
    guarded(() => {
      const graph = graphOf(figma)
      const link = setPrototypeLink(graph, args.id, {
        destinationId: args.destination,
        trigger: args.trigger,
        navigation: args.navigation,
        transition: args.transition,
        duration: args.duration,
        easing: args.easing,
        timeout: args.timeout,
        linkId: args.link,
        action: args.action
      })
      return {
        link,
        links: listPrototypeLinks(graph, args.id).filter(
          (item) => item.id === link && item.nodeId === args.id
        )
      }
    })
})

export const removePrototypeLinkTool = defineTool({
  name: 'remove_prototype_link',
  description:
    'Remove prototype links from a layer: one action of a link (link and action), a whole link, the links of a trigger, or all of them. Actions that do something else, such as opening a URL, stay.',
  execution: { kind: 'sync', mutation: 'document' },
  input: v.strictObject({
    id: v.pipe(v.string(), v.description('ID of the layer the link is on')),
    link: v.optional(v.pipe(v.string(), v.description('ID of the link, from list_prototype_links'))),
    action: v.optional(
      v.pipe(v.number(), v.description('Remove only this action of the link; needs link'))
    ),
    trigger: v.optional(v.pipe(v.picklist(PROTOTYPE_TRIGGERS), v.description('Remove the links with this trigger')))
  }),
  execute: (figma, args) =>
    guarded(() => ({
      removed: removePrototypeLinks(graphOf(figma), args.id, {
        linkId: args.link,
        trigger: args.trigger,
        action: args.action
      })
    }))
})

export const listPrototypeLinksTool = defineTool({
  name: 'list_prototype_links',
  description:
    'List the prototype links on a page or on a layer and the layers inside it, and the flow starting points of the page.',
  execution: { kind: 'sync', mutation: 'none' },
  input: v.strictObject({
    id: v.optional(
      v.pipe(nodeIdInputSchema, v.description('Page or layer ID; the current page when omitted'))
    )
  }),
  execute: (figma, args) =>
    guarded(() => {
      const graph = graphOf(figma)
      const rootId = args.id ?? figma.currentPage.id
      if (!graph.getNode(rootId)) throw new Error(`Node "${rootId}" not found`)
      const page = graph.getNode(rootId)?.type === 'CANVAS' ? rootId : undefined
      return {
        links: listPrototypeLinks(graph, rootId),
        ...(page ? { flowStarts: listFlowStarts(graph, page) } : {})
      }
    })
})

export const setFlowStartTool = defineTool({
  name: 'set_flow_start',
  description:
    'Make a screen frame on a page or in a page section the starting point of a prototype flow, or clear it. A page can hold several flows.',
  execution: { kind: 'sync', mutation: 'document' },
  input: v.strictObject({
    id: v.pipe(v.string(), v.description('ID of the screen frame on a page or in a page section')),
    name: v.optional(v.pipe(v.string(), v.description('Flow name; the frame name when omitted'))),
    clear: v.optional(v.pipe(v.boolean(), v.description('Remove the starting point instead')))
  }),
  execute: (figma, args) =>
    guarded(() => {
      const graph = graphOf(figma)
      const frame = graph.getNode(args.id)
      if (!frame) throw new Error(`Node "${args.id}" not found`)
      setFlowStart(graph, args.id, args.clear ? null : (args.name ?? frame.name))
      return { id: args.id, flowStart: args.clear ? null : (args.name ?? frame.name) }
    })
})

export const PROTOTYPE_TOOLS = [
  setPrototypeLinkTool,
  removePrototypeLinkTool,
  listPrototypeLinksTool,
  setFlowStartTool
]
