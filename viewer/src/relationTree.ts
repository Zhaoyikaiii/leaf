import type {GlobalEdge, GlobalNode} from './globalTypes.ts'
import {fuzzyScoreText} from './commands.ts'

export type RelationDirection = 'all' | 'outgoing' | 'incoming'

export interface RelationEntry {
  key: string
  direction: 'outgoing' | 'incoming'
  relation: string
  isHierarchy: boolean
  node: GlobalNode
  isOpen: boolean
  groupIndex: number
  isLastInGroup: boolean
}

export interface RelationGroup {
  key: string
  direction: 'outgoing' | 'incoming'
  relation: string
  isHierarchy: boolean
  entries: RelationEntry[]
}

export interface RelationTreeResult {
  groups: RelationGroup[]
  flat: RelationEntry[]
  counts: {
    all: number
    outgoing: number
    incoming: number
  }
}

export function buildRelationTree(
  anchorPath: string,
  edges: readonly GlobalEdge[],
  nodes: ReadonlyMap<string, GlobalNode>,
  direction: RelationDirection = 'all',
  query = '',
  openPaths: ReadonlySet<string> = new Set(),
): RelationTreeResult {
  if (!anchorPath) {
    return {groups: [], flat: [], counts: {all: 0, outgoing: 0, incoming: 0}}
  }

  const rawMap = new Map<string, {
    direction: 'outgoing' | 'incoming'
    relation: string
    isHierarchy: boolean
    node: GlobalNode
    score: number
  }>()

  let totalOut = 0
  let totalIn = 0
  const seenCount = new Set<string>()
  const trimmed = query.trim()

  for (const edge of edges) {
    let dir: 'outgoing' | 'incoming'
    let targetPath: string
    if (edge.source === anchorPath && edge.target !== anchorPath) {
      dir = 'outgoing'
      targetPath = edge.target
    } else if (edge.target === anchorPath && edge.source !== anchorPath) {
      dir = 'incoming'
      targetPath = edge.source
    } else {
      continue
    }

    const rel = edge.relation || 'links_to'
    const dedup = `${dir}:${rel}:${targetPath}`
    if (seenCount.has(dedup)) continue
    seenCount.add(dedup)

    if (dir === 'outgoing') totalOut += 1
    else totalIn += 1

    if (direction !== 'all' && dir !== direction) continue

    const node: GlobalNode = nodes.get(targetPath) || {path: targetPath, title: targetPath.split('/').pop() || targetPath, node_type: 'note'}
    let score = 0
    if (trimmed) {
      const titleScore = fuzzyScoreText(node.title, trimmed)
      const pathScore = fuzzyScoreText(node.path, trimmed)
      const relScore = fuzzyScoreText(rel, trimmed)
      const best = Math.max(
        titleScore !== null ? titleScore + 20 : -Infinity,
        pathScore !== null ? pathScore + 5 : -Infinity,
        relScore !== null ? relScore : -Infinity,
      )
      if (!Number.isFinite(best)) continue
      score = best
    }

    rawMap.set(dedup, {
      direction: dir,
      relation: rel,
      isHierarchy: !!edge.is_hierarchy,
      node,
      score,
    })
  }

  const groupBuckets = new Map<string, {
    key: string
    direction: 'outgoing' | 'incoming'
    relation: string
    isHierarchy: boolean
    items: {node: GlobalNode; score: number}[]
  }>()

  for (const item of rawMap.values()) {
    const gKey = `${item.direction}:${item.relation}`
    let bucket = groupBuckets.get(gKey)
    if (!bucket) {
      bucket = {
        key: gKey,
        direction: item.direction,
        relation: item.relation,
        isHierarchy: item.isHierarchy,
        items: [],
      }
      groupBuckets.set(gKey, bucket)
    }
    if (item.isHierarchy) bucket.isHierarchy = true
    bucket.items.push({node: item.node, score: item.score})
  }

  const sortedBuckets = [...groupBuckets.values()].sort((a, b) => {
    if (a.direction !== b.direction) return a.direction === 'outgoing' ? -1 : 1
    if (a.isHierarchy !== b.isHierarchy) return a.isHierarchy ? -1 : 1
    if (a.items.length !== b.items.length) return b.items.length - a.items.length
    return a.relation.localeCompare(b.relation)
  })

  const groups: RelationGroup[] = []
  const flat: RelationEntry[] = []

  sortedBuckets.forEach((bucket, groupIndex) => {
    bucket.items.sort((a, b) => {
      if (trimmed && a.score !== b.score) return b.score - a.score
      const aOpen = openPaths.has(a.node.path) ? 1 : 0
      const bOpen = openPaths.has(b.node.path) ? 1 : 0
      if (aOpen !== bOpen) return bOpen - aOpen
      return a.node.title.localeCompare(b.node.title)
    })

    const entries: RelationEntry[] = bucket.items.map((item, idx) => ({
      key: `${bucket.key}:${item.node.path}`,
      direction: bucket.direction,
      relation: bucket.relation,
      isHierarchy: bucket.isHierarchy,
      node: item.node,
      isOpen: openPaths.has(item.node.path),
      groupIndex,
      isLastInGroup: idx === bucket.items.length - 1,
    }))
    groups.push({
      key: bucket.key,
      direction: bucket.direction,
      relation: bucket.relation,
      isHierarchy: bucket.isHierarchy,
      entries,
    })
    flat.push(...entries)
  })

  return {
    groups,
    flat,
    counts: {
      all: totalOut + totalIn,
      outgoing: totalOut,
      incoming: totalIn,
    },
  }
}

export function extractPreviewExcerpt(markdown: string, maxLines = 18): {frontmatter: [string, string][]; body: string} {
  const normalized = markdown.replace(/\r\n/g, '\n')
  const frontmatter: [string, string][] = []
  let rest = normalized
  if (rest.startsWith('---\n')) {
    const end = rest.indexOf('\n---', 4)
    if (end !== -1) {
      const yaml = rest.slice(4, end)
      for (const line of yaml.split('\n')) {
        const m = /^([a-zA-Z0-9_-]+)\s*:\s*(.+)$/.exec(line.trim())
        if (m && frontmatter.length < 6) frontmatter.push([m[1], m[2].replace(/^["']|["']$/g, '')])
      }
      const after = rest.indexOf('\n', end + 4)
      rest = after === -1 ? '' : rest.slice(after + 1)
    }
  }
  const lines = rest.trim().split('\n')
  const clipped = lines.slice(0, maxLines).join('\n')
  return {frontmatter, body: lines.length > maxLines ? `${clipped}\n…` : clipped}
}
