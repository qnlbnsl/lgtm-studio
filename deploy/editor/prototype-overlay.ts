import type { Canvas } from 'canvaskit-wasm'

import type { SceneGraph, SceneNode } from '@open-pencil/scene-graph'

import type { SkiaRenderer } from '#core/canvas/renderer'
import { listPrototypeLinks } from '#core/prototype/links'

const LINE_WIDTH = 2
const ARROW = 8
const HANDLE = 3

/**
 * A connector for every prototype link on the selected layers and the layers inside them, from
 * the layer's right edge to the left edge of the frame it opens, ending in an arrow, as Figma
 * draws a link while its layer is selected. Drawn in screen pixels, so it looks the same at every zoom.
 */
export function drawPrototypeLinks(
  r: SkiaRenderer,
  canvas: Canvas,
  graph: SceneGraph,
  selectedIds: Set<string>
): void {
  if (selectedIds.size === 0) return
  const seen = new Set<string>()
  const links = [...selectedIds].flatMap((id) => listPrototypeLinks(graph, id)).filter((link) => {
    const key = `${link.id}:${link.nodeId}`
    if (seen.has(key)) return false
    seen.add(key)
    return link.destinationId !== null
  })
  if (links.length === 0) return

  const toScreen = (node: SceneNode, fx: number, fy: number) => {
    const position = graph.getAbsolutePosition(node.id)
    return {
      x: (position.x + node.width * fx) * r.zoom + r.panX,
      y: (position.y + node.height * fy) * r.zoom + r.panY
    }
  }
  const color = r.selColor()
  r.auxStroke.setStrokeWidth(LINE_WIDTH)
  r.auxStroke.setColor(color)
  r.auxFill.setColor(color)
  for (const link of links) {
    const source = graph.getNode(link.nodeId)
    const destination = link.destinationId ? graph.getNode(link.destinationId) : undefined
    if (!source || !destination) continue
    const from = toScreen(source, 1, 0.5)
    const toLeft = toScreen(destination, 0, 0.5)
    const toRight = toScreen(destination, 1, 0.5)
    // Enter from the left when the frame is to the right, else from the right.
    const enterLeft = toLeft.x >= from.x
    const to = enterLeft ? toLeft : toRight
    const reach = Math.max(40, Math.abs(to.x - from.x) / 2)
    const direction = enterLeft ? 1 : -1
    const path = new r.ck.Path()
    try {
      path.moveTo(from.x, from.y)
      path.cubicTo(from.x + reach, from.y, to.x - direction * reach, to.y, to.x, to.y)
      canvas.drawPath(path, r.auxStroke)
    } finally {
      path.delete()
    }
    const head = new r.ck.Path()
    try {
      head.moveTo(to.x, to.y)
      head.lineTo(to.x - direction * ARROW, to.y - ARROW / 2)
      head.lineTo(to.x - direction * ARROW, to.y + ARROW / 2)
      head.close()
      canvas.drawPath(head, r.auxFill)
    } finally {
      head.delete()
    }
    canvas.drawCircle(from.x, from.y, HANDLE, r.auxFill)
  }
}
