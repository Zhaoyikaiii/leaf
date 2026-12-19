import type {GlobalNode} from './globalTypes.ts'
import {fuzzyScoreText} from './commands.ts'

export type SpatialDirection = 'left' | 'right' | 'up' | 'down'

export interface SpatialCard {
  path: string
  x: number
  y: number
  w: number
  h: number
}

export function pickSpatialCard(
  cards: readonly SpatialCard[],
  activePath: string,
  direction: SpatialDirection,
): string | null {
  if (cards.length < 2) return null
  const current = cards.find(c => c.path === activePath) || cards[0]
  const cx = current.x + current.w / 2
  const cy = current.y + current.h / 2

  let best: {path: string; cost: number} | null = null
  for (const card of cards) {
    if (card.path === current.path) continue
    const dx = (card.x + card.w / 2) - cx
    const dy = (card.y + card.h / 2) - cy
    let primary: number
    let secondary: number
    if (direction === 'left') {
      if (dx >= -8) continue
      primary = -dx
      secondary = Math.abs(dy)
    } else if (direction === 'right') {
      if (dx <= 8) continue
      primary = dx
      secondary = Math.abs(dy)
    } else if (direction === 'up') {
      if (dy >= -8) continue
      primary = -dy
      secondary = Math.abs(dx)
    } else {
      if (dy <= 8) continue
      primary = dy
      secondary = Math.abs(dx)
    }
    const cost = primary + secondary * 2.2
    if (!best || cost < best.cost) best = {path: card.path, cost}
  }
  if (best) return best.path

  // Wrap smoothly when already at the edge of the canvas layout.
  const ordered = [...cards].sort((a, b) => (
    direction === 'up' || direction === 'down'
      ? a.y - b.y || a.x - b.x
      : a.x - b.x || a.y - b.y
  ))
  const idx = Math.max(0, ordered.findIndex(c => c.path === current.path))
  const delta = direction === 'left' || direction === 'up' ? -1 : 1
  return ordered[(idx + delta + ordered.length) % ordered.length]?.path ?? null
}

export interface NamedNoteMatch {
  node: GlobalNode
  isOpen: boolean
  score: number
}

export function fuzzyFindNotesByName(
  nodes: readonly GlobalNode[],
  query: string,
  openPaths: ReadonlySet<string> = new Set(),
  limit = 80,
): NamedNoteMatch[] {
  const trimmed = query.trim()
  if (!trimmed) {
    return [...nodes]
      .sort((a, b) => {
        const ao = openPaths.has(a.path) ? 1 : 0
        const bo = openPaths.has(b.path) ? 1 : 0
        if (ao !== bo) return bo - ao
        return a.title.localeCompare(b.title)
      })
      .slice(0, limit)
      .map(node => ({node, isOpen: openPaths.has(node.path), score: 0}))
  }

  const lower = trimmed.toLowerCase()
  const scored: NamedNoteMatch[] = []
  for (const node of nodes) {
    const title = node.title || ''
    const baseName = node.path.split('/').pop()?.replace(/\.md$/i, '') || ''
    const titleScore = fuzzyScoreText(title, trimmed)
    const baseScore = fuzzyScoreText(baseName, trimmed)
    const pathScore = fuzzyScoreText(node.path, trimmed)
    let best = -Infinity
    if (titleScore !== null) {
      let bonus = 50
      const tl = title.toLowerCase()
      if (tl === lower) bonus += 80
      else if (tl.startsWith(lower)) bonus += 40
      best = Math.max(best, titleScore + bonus)
    }
    if (baseScore !== null) {
      best = Math.max(best, baseScore + 35)
    }
    if (pathScore !== null) {
      best = Math.max(best, pathScore + 10)
    }
    if (!Number.isFinite(best)) continue
    if (openPaths.has(node.path)) best += 4
    scored.push({node, isOpen: openPaths.has(node.path), score: best})
  }

  scored.sort((a, b) => b.score - a.score || a.node.title.length - b.node.title.length || a.node.path.localeCompare(b.node.path))
  return scored.slice(0, limit)
}
