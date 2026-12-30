import type { Canvas } from '@open-pencil/canvaskit'

import { listPrototypeLinks } from '@open-pencil/scene-graph'
import type { SceneGraph } from '@open-pencil/scene-graph'

import type { SkiaRenderer } from '#core/canvas/renderer/skia'
import type { RotationPreview } from '#core/geometry'

const LINE_WIDTH = 2
const ARROW = 8
const HANDLE = 3

/**
 * A connector for every prototype link on the selected layers and the layers inside them, from
 * the layer's right edge to the left edge of the frame it opens, ending in an arrow, as Figma
 * draws a link while its layer is selected. The ends follow each layer's world matrix, so a
 * rotated, mirrored or nested layer keeps its connector at its edge, and the line is drawn in
 * screen pixels, so it looks the same at every zoom.
 */
export function drawPrototypeLinks(
  r: SkiaRenderer,
  canvas: Canvas,
  graph: SceneGraph,
  selectedIds: ReadonlySet<string>,
  preview?: RotationPreview | null
): void {
  if (selectedIds.size === 0) return
  const seen = new Set<string>()
  const links = [...selectedIds].flatMap((id) => listPrototypeLinks(graph, id)).filter((link) => {
    const key = `${link.id}:${link.action}:${link.nodeId}`
    if (seen.has(key)) return false
    seen.add(key)
    return link.destinationId !== null
  })
  if (links.length === 0) return

  const geometry = r.sceneGeometry(graph, preview)
  const color = r.selColor()
  r.auxStroke.setStrokeWidth(LINE_WIDTH)
  r.auxStroke.setColor(color)
  r.auxFill.setColor(color)
  for (const link of links) {
    const source = graph.getNode(link.nodeId)
    const destination = link.destinationId ? graph.getNode(link.destinationId) : undefined
    if (!source || !destination) continue
    const from = geometry.toScreen(source, { x: source.width, y: source.height / 2 }, r)
    const toLeft = geometry.toScreen(destination, { x: 0, y: destination.height / 2 }, r)
    const toRight = geometry.toScreen(
      destination,
      { x: destination.width, y: destination.height / 2 },
      r
    )
    // Enter from the left when the frame is to the right, else from the right.
    const enterLeft = toLeft.x >= from.x
    const to = enterLeft ? toLeft : toRight
    const reach = Math.max(40, Math.abs(to.x - from.x) / 2)
    const direction = enterLeft ? 1 : -1

    const curve = new r.ck.PathBuilder()
    curve.moveTo(from.x, from.y)
    curve.cubicTo(from.x + reach, from.y, to.x - direction * reach, to.y, to.x, to.y)
    const line = curve.detachAndDelete()
    try {
      canvas.drawPath(line, r.auxStroke)
    } finally {
      line.delete()
    }

    const tip = new r.ck.PathBuilder()
    tip.moveTo(to.x, to.y)
    tip.lineTo(to.x - direction * ARROW, to.y - ARROW / 2)
    tip.lineTo(to.x - direction * ARROW, to.y + ARROW / 2)
    tip.close()
    const head = tip.detachAndDelete()
    try {
      canvas.drawPath(head, r.auxFill)
    } finally {
      head.delete()
    }
    canvas.drawCircle(from.x, from.y, HANDLE, r.auxFill)
  }
}
