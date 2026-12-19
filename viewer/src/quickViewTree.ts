import type {SearchItem} from './api.ts'
import type {GlobalNode} from './globalTypes.ts'
import {fuzzyScoreText} from './commands.ts'

export interface QuickViewEntry {
  key: string
  item: SearchItem
  node: GlobalNode
  folder: string
  isOpen: boolean
  groupIndex: number
  isLastInGroup: boolean
}

export interface QuickViewGroup {
  key: string
  label: string
  entries: QuickViewEntry[]
}

export interface QuickViewTreeResult {
  groups: QuickViewGroup[]
  flat: QuickViewEntry[]
  total: number
}

function folderGroupOf(path: string): string {
  const slash = path.indexOf('/')
  return slash > 0 ? path.slice(0, slash) + '/' : './'
}

export function buildQuickViewTree(
  items: readonly SearchItem[],
  nodes: ReadonlyMap<string, GlobalNode>,
  query = '',
  openPaths: ReadonlySet<string> = new Set(),
): QuickViewTreeResult {
  const trimmed = query.trim()
  const buckets = new Map<string, {key: string; label: string; rows: {item: SearchItem; node: GlobalNode; folder: string; score: number}[]}>()

  for (const item of items) {
    const node: GlobalNode = nodes.get(item.path) || {
      path: item.path,
      title: item.title || item.path.split('/').pop() || item.path,
      node_type: 'note',
    }
    const folder = folderGroupOf(item.path)
    let score = 0
    if (trimmed) {
      const titleScore = fuzzyScoreText(node.title, trimmed)
      const pathScore = fuzzyScoreText(item.path, trimmed)
      const snippetScore = item.snippet ? fuzzyScoreText(item.snippet, trimmed) : null
      const best = Math.max(
        titleScore !== null ? titleScore + 25 : -Infinity,
        pathScore !== null ? pathScore + 10 : -Infinity,
        snippetScore !== null ? snippetScore : -Infinity,
      )
      if (!Number.isFinite(best)) continue
      score = best
    }

    let bucket = buckets.get(folder)
    if (!bucket) {
      bucket = {key: folder, label: folder, rows: []}
      buckets.set(folder, bucket)
    }
    bucket.rows.push({item, node, folder, score})
  }

  const sortedBuckets = [...buckets.values()].sort((a, b) => {
    if (a.rows.length !== b.rows.length) return b.rows.length - a.rows.length
    return a.label.localeCompare(b.label)
  })

  const groups: QuickViewGroup[] = []
  const flat: QuickViewEntry[] = []

  sortedBuckets.forEach((bucket, groupIndex) => {
    bucket.rows.sort((a, b) => {
      if (trimmed && a.score !== b.score) return b.score - a.score
      const ao = openPaths.has(a.item.path) ? 1 : 0
      const bo = openPaths.has(b.item.path) ? 1 : 0
      if (ao !== bo) return bo - ao
      return a.node.title.localeCompare(b.node.title)
    })

    const entries: QuickViewEntry[] = bucket.rows.map((r, idx) => ({
      key: `${bucket.key}:${r.item.path}`,
      item: r.item,
      node: r.node,
      folder: r.folder,
      isOpen: openPaths.has(r.item.path),
      groupIndex,
      isLastInGroup: idx === bucket.rows.length - 1,
    }))
    groups.push({key: bucket.key, label: bucket.label, entries})
    flat.push(...entries)
  })

  return {groups, flat, total: items.length}
}
