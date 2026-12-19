import type {SchemaOverview} from './mygo'

export interface SchemaGraphNode {
  id: string
  noteCount: number
  ruleCount: number
  declared: boolean
  wildcard?: boolean
  hasNaming: boolean
  hasLayout: boolean
  hasConstraints: boolean
  hasRequiredHeadings: boolean
  requiredKeyCount: number
  propertyCount: number
  x: number
  y: number
  w: number
  h: number
}

export interface SchemaGraphEdge {
  id: string
  from: string
  to: string
  relation: string
  declared: boolean
  count: number
  isHierarchy: boolean
  acyclic: boolean
  isSupersession: boolean
  exclusiveGroup?: string
  treeScope?: string
  description?: string
  selfLoop: boolean
  path: string
  labelX: number
  labelY: number
}

export interface SchemaGraphLayout {
  nodes: SchemaGraphNode[]
  edges: SchemaGraphEdge[]
  width: number
  height: number
}

export const NODE_W = 196
export const NODE_H = 74
const GAP_X = 124
const GAP_Y = 66
const PAD = 56
export const WILDCARD_ID = '*'

interface RawEdge {
  from: string
  to: string
  relation: string
  declared: boolean
  count: number
  isHierarchy: boolean
  acyclic: boolean
  isSupersession: boolean
  exclusiveGroup?: string
  treeScope?: string
  description?: string
}

function addNodeMeta(map: Map<string, SchemaGraphNode>, id: string, declared: boolean, wildcard = false) {
  let node = map.get(id)
  if (!node) {
    node = {
      id,
      noteCount: 0,
      ruleCount: 0,
      declared,
      wildcard,
      hasNaming: false,
      hasLayout: false,
      hasConstraints: false,
      hasRequiredHeadings: false,
      requiredKeyCount: 0,
      propertyCount: 0,
      x: 0,
      y: 0,
      w: NODE_W,
      h: NODE_H,
    }
    map.set(id, node)
  } else if (declared) {
    node.declared = true
  }
  return node
}

export function buildSchemaGraph(overview: SchemaOverview): SchemaGraphLayout {
  const nodeMap = new Map<string, SchemaGraphNode>()
  const reqKeysByEntity = new Map<string, Set<string>>()
  const propNamesByEntity = new Map<string, Set<string>>()

  for (const rule of overview.entities) {
    const node = addNodeMeta(nodeMap, rule.entity, true)
    node.ruleCount += 1
    if (rule.naming) node.hasNaming = true
    if (rule.layout) node.hasLayout = true
    if (rule.constraints?.length) node.hasConstraints = true
    if (rule.required_headings?.length) node.hasRequiredHeadings = true
    const rk = reqKeysByEntity.get(rule.entity) ?? new Set<string>()
    for (const k of rule.required_keys ?? []) rk.add(k)
    reqKeysByEntity.set(rule.entity, rk)
    const pn = propNamesByEntity.get(rule.entity) ?? new Set<string>()
    for (const p of rule.properties ?? []) pn.add(p.name)
    propNamesByEntity.set(rule.entity, pn)
  }

  for (const [entity, count] of Object.entries(overview.entity_counts || {})) {
    const node = addNodeMeta(nodeMap, entity, false)
    node.noteCount = count
  }

  for (const node of nodeMap.values()) {
    node.requiredKeyCount = reqKeysByEntity.get(node.id)?.size ?? 0
    node.propertyCount = propNamesByEntity.get(node.id)?.size ?? 0
  }

  const observed = overview.observed_edges ?? []
  const observedByTriple = new Map<string, number>()
  const observedByRel = new Map<string, typeof observed>()
  for (const e of observed) {
    observedByTriple.set(`${e.from}\0${e.to}\0${e.relation}`, e.count)
    const list = observedByRel.get(e.relation)
    if (list) list.push(e)
    else observedByRel.set(e.relation, [e])
  }

  const edgeMap = new Map<string, RawEdge>()
  const addEdge = (edge: RawEdge) => {
    const key = `${edge.from}\0${edge.to}\0${edge.relation}`
    const prev = edgeMap.get(key)
    if (!prev) {
      edgeMap.set(key, edge)
    } else {
      prev.declared = prev.declared || edge.declared
      prev.count = Math.max(prev.count, edge.count)
      prev.isHierarchy = prev.isHierarchy || edge.isHierarchy
      prev.acyclic = prev.acyclic || edge.acyclic
      prev.isSupersession = prev.isSupersession || edge.isSupersession
      if (edge.exclusiveGroup) prev.exclusiveGroup = edge.exclusiveGroup
      if (edge.treeScope) prev.treeScope = edge.treeScope
      if (edge.description) prev.description = edge.description
    }
  }

  const declaredRelNames = new Set<string>()
  for (const rel of overview.relations) {
    declaredRelNames.add(rel.name)
    const froms = rel.from?.length ? rel.from : null
    const tos = rel.to?.length ? rel.to : null
    if (froms && tos) {
      for (const f of froms) {
        addNodeMeta(nodeMap, f, true)
        for (const t of tos) {
          addNodeMeta(nodeMap, t, true)
          addEdge({
            from: f,
            to: t,
            relation: rel.name,
            declared: true,
            count: observedByTriple.get(`${f}\0${t}\0${rel.name}`) ?? 0,
            isHierarchy: !!rel.is_hierarchy,
            acyclic: !!rel.acyclic,
            isSupersession: !!rel.is_supersession,
            exclusiveGroup: rel.exclusive_group,
            treeScope: rel.tree_scope,
            description: rel.description,
          })
        }
      }
      continue
    }

    // Wildcard endpoint(s): prefer concrete observed entity pairs in the vault.
    const matches = (observedByRel.get(rel.name) ?? []).filter(
      e => (!froms || froms.includes(e.from)) && (!tos || tos.includes(e.to)),
    )
    if (matches.length) {
      for (const m of matches) {
        addNodeMeta(nodeMap, m.from, false)
        addNodeMeta(nodeMap, m.to, false)
        addEdge({
          from: m.from,
          to: m.to,
          relation: rel.name,
          declared: true,
          count: m.count,
          isHierarchy: !!rel.is_hierarchy,
          acyclic: !!rel.acyclic,
          isSupersession: !!rel.is_supersession,
          exclusiveGroup: rel.exclusive_group,
          treeScope: rel.tree_scope,
          description: rel.description,
        })
      }
    } else {
      const fList = froms ?? [WILDCARD_ID]
      const tList = tos ?? [WILDCARD_ID]
      for (const f of fList) {
        addNodeMeta(nodeMap, f, f !== WILDCARD_ID, f === WILDCARD_ID)
        for (const t of tList) {
          addNodeMeta(nodeMap, t, t !== WILDCARD_ID, t === WILDCARD_ID)
          addEdge({
            from: f,
            to: t,
            relation: rel.name,
            declared: true,
            count: overview.relation_counts?.[rel.name] ?? 0,
            isHierarchy: !!rel.is_hierarchy,
            acyclic: !!rel.acyclic,
            isSupersession: !!rel.is_supersession,
            exclusiveGroup: rel.exclusive_group,
            treeScope: rel.tree_scope,
            description: rel.description,
          })
        }
      }
    }
  }

  // Include observed undeclared relations (e.g. links_to) so even schema-less vaults show live topology.
  for (const obs of observed) {
    if (declaredRelNames.has(obs.relation)) continue
    addNodeMeta(nodeMap, obs.from, false)
    addNodeMeta(nodeMap, obs.to, false)
    addEdge({
      from: obs.from,
      to: obs.to,
      relation: obs.relation,
      declared: false,
      count: obs.count,
      isHierarchy: false,
      acyclic: false,
      isSupersession: false,
    })
  }

  if (!nodeMap.size) {
    addNodeMeta(nodeMap, 'note', false)
  }

  const nodes = [...nodeMap.values()]
  const rawEdges = [...edgeMap.values()]

  // Compute deterministic layered ranks along hierarchy edges (parent -> child left-to-right;
  // in Wuwei hierarchy edges go child -> parent, so target is placed to the left of source).
  const rank = new Map<string, number>()
  const parentsOf = new Map<string, Set<string>>()
  const childrenOf = new Map<string, Set<string>>()
  for (const e of rawEdges) {
    if (!e.isHierarchy || e.from === e.to) continue
    // e.from declares belongs_to/parent -> e.to, meaning e.to is the parent of e.from.
    const ps = parentsOf.get(e.from) ?? new Set<string>()
    ps.add(e.to)
    parentsOf.set(e.from, ps)
    const cs = childrenOf.get(e.to) ?? new Set<string>()
    cs.add(e.from)
    childrenOf.set(e.to, cs)
  }

  const hasHierarchy = parentsOf.size > 0
  if (hasHierarchy) {
    // BFS longest-path rank from hierarchy roots (bounded to handle cycles safely).
    const roots = nodes.filter(n => !parentsOf.get(n.id)?.size && childrenOf.get(n.id)?.size)
    const queue = roots.map(r => r.id)
    for (const r of queue) rank.set(r, 0)
    let steps = 0
    while (queue.length && steps < nodes.length * nodes.length + 16) {
      steps++
      const cur = queue.shift()!
      const curRank = rank.get(cur) ?? 0
      for (const child of childrenOf.get(cur) ?? []) {
        const nextRank = Math.min(curRank + 1, nodes.length - 1)
        if ((rank.get(child) ?? -1) < nextRank) {
          rank.set(child, nextRank)
          queue.push(child)
        }
      }
    }
    // Place remaining unranked nodes neatly in column 0 or 1 depending on connections.
    const maxRank = Math.max(0, ...rank.values())
    for (const n of nodes) {
      if (rank.has(n.id)) continue
      if (n.wildcard) {
        rank.set(n.id, maxRank + 1)
      } else {
        const connectedToRanked = rawEdges.find(e => (e.from === n.id && rank.has(e.to)) || (e.to === n.id && rank.has(e.from)))
        if (connectedToRanked) {
          const peer = connectedToRanked.from === n.id ? connectedToRanked.to : connectedToRanked.from
          rank.set(n.id, Math.min(maxRank + 1, (rank.get(peer) ?? 0) + 1))
        } else {
          rank.set(n.id, 0)
        }
      }
    }
  } else {
    // Balanced multi-column grid sorted by declared first, then degree + note count.
    const degree = new Map<string, number>()
    for (const e of rawEdges) {
      degree.set(e.from, (degree.get(e.from) ?? 0) + 1)
      if (e.from !== e.to) degree.set(e.to, (degree.get(e.to) ?? 0) + 1)
    }
    const sorted = [...nodes].sort((a, b) =>
      Number(b.declared) - Number(a.declared) ||
      Number(!!a.wildcard) - Number(!!b.wildcard) ||
      (degree.get(b.id) ?? 0) - (degree.get(a.id) ?? 0) ||
      b.noteCount - a.noteCount ||
      a.id.localeCompare(b.id),
    )
    const cols = Math.min(3, Math.max(1, Math.ceil(Math.sqrt(sorted.length))))
    sorted.forEach((n, idx) => rank.set(n.id, idx % cols))
  }

  const columns = new Map<number, SchemaGraphNode[]>()
  for (const n of nodes) {
    const col = rank.get(n.id) ?? 0
    const bucket = columns.get(col)
    if (bucket) bucket.push(n)
    else columns.set(col, [n])
  }
  const sortedCols = [...columns.keys()].sort((a, b) => a - b)
  const maxRows = Math.max(1, ...sortedCols.map(c => columns.get(c)!.length))
  const totalHeight = maxRows * NODE_H + (maxRows - 1) * GAP_Y

  sortedCols.forEach((colKey, colIdx) => {
    const colNodes = columns.get(colKey)!
    colNodes.sort((a, b) => Number(b.declared) - Number(a.declared) || b.noteCount - a.noteCount || a.id.localeCompare(b.id))
    const colHeight = colNodes.length * NODE_H + (colNodes.length - 1) * GAP_Y
    const startY = PAD + Math.round((totalHeight - colHeight) / 2)
    const x = PAD + colIdx * (NODE_W + GAP_X)
    colNodes.forEach((node, rowIdx) => {
      node.x = x
      node.y = startY + rowIdx * (NODE_H + GAP_Y)
    })
  })

  // Route edges with clean curve separation for parallel or bidirectional edges & self-loops.
  const pairGroups = new Map<string, RawEdge[]>()
  for (const e of rawEdges) {
    const pairKey = e.from <= e.to ? `${e.from}\0${e.to}` : `${e.to}\0${e.from}`
    const list = pairGroups.get(pairKey)
    if (list) list.push(e)
    else pairGroups.set(pairKey, [e])
  }

  const edges: SchemaGraphEdge[] = []
  let maxX = PAD * 2 + sortedCols.length * NODE_W + Math.max(0, sortedCols.length - 1) * GAP_X
  let maxY = PAD * 2 + totalHeight

  for (const group of pairGroups.values()) {
    group.forEach((e, idx) => {
      const a = nodeMap.get(e.from)!
      const b = nodeMap.get(e.to)!
      const id = `${e.from}->${e.to}:${e.relation}`
      if (e.from === e.to) {
        const loopH = 40 + idx * 28
        const x1 = a.x + a.w * 0.32
        const x2 = a.x + a.w * 0.68
        const y0 = a.y
        const topY = y0 - loopH
        const path = `M ${x1} ${y0} C ${x1 - 14} ${topY}, ${x2 + 14} ${topY}, ${x2} ${y0}`
        const labelX = (x1 + x2) / 2
        const labelY = topY + 6
        if (topY < 16) {
          // Shift everything down later if needed; track minimum via padding below.
        }
        edges.push({...e, id, selfLoop: true, path, labelX, labelY})
        return
      }

      const acx = a.x + a.w / 2
      const acy = a.y + a.h / 2
      const bcx = b.x + b.w / 2
      const bcy = b.y + b.h / 2
      const dx = bcx - acx
      const dy = bcy - acy
      const horizontal = Math.abs(dx) >= Math.abs(dy)
      const offsetIndex = idx - (group.length - 1) / 2
      const spread = offsetIndex * 30

      let sx: number, sy: number, tx: number, ty: number
      let c1x: number, c1y: number, c2x: number, c2y: number

      if (horizontal) {
        const goRight = dx >= 0
        sx = goRight ? a.x + a.w : a.x
        tx = goRight ? b.x : b.x + b.w
        const edgeShift = Math.max(-22, Math.min(22, offsetIndex * 14))
        sy = acy + edgeShift
        ty = bcy + edgeShift
        const midX = (sx + tx) / 2
        c1x = midX
        c1y = sy + spread
        c2x = midX
        c2y = ty + spread
      } else {
        const goDown = dy >= 0
        sy = goDown ? a.y + a.h : a.y
        ty = goDown ? b.y : b.y + b.h
        const edgeShift = Math.max(-44, Math.min(44, offsetIndex * 22))
        sx = acx + edgeShift
        tx = bcx + edgeShift
        const midY = (sy + ty) / 2
        c1x = sx + spread
        c1y = midY
        c2x = tx + spread
        c2y = midY
      }

      const path = `M ${sx} ${sy} C ${c1x} ${c1y}, ${c2x} ${c2y}, ${tx} ${ty}`
      // Cubic Bézier midpoint at t = 0.5
      const labelX = 0.125 * sx + 0.375 * c1x + 0.375 * c2x + 0.125 * tx
      const labelY = 0.125 * sy + 0.375 * c1y + 0.375 * c2y + 0.125 * ty
      edges.push({...e, id, selfLoop: false, path, labelX, labelY})
    })
  }

  // Ensure self-loops above top row never clip below y = 24.
  const minLabelY = edges.reduce((m, e) => Math.min(m, e.labelY - 18), 24)
  if (minLabelY < 24) {
    const shift = Math.ceil(24 - minLabelY)
    for (const n of nodes) n.y += shift
    for (const e of edges) {
      e.labelY += shift
      if (e.selfLoop) {
        const a = nodeMap.get(e.from)!
        const loopH = a.y - (e.labelY - 6)
        const x1 = a.x + a.w * 0.32
        const x2 = a.x + a.w * 0.68
        const topY = a.y - loopH
        e.path = `M ${x1} ${a.y} C ${x1 - 14} ${topY}, ${x2 + 14} ${topY}, ${x2} ${a.y}`
      } else {
        e.path = e.path.replace(/([MC]\s*-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)|,\s*(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)/g, (_match, p1, y1, p2, y2) => {
          if (p1 !== undefined) return `${p1} ${Number(y1) + shift}`
          return `, ${p2} ${Number(y2) + shift}`
        })
      }
    }
    maxY += shift
  }

  maxX = Math.max(maxX, ...nodes.map(n => n.x + n.w + PAD))
  maxY = Math.max(maxY, ...nodes.map(n => n.y + n.h + PAD))

  return {nodes, edges, width: Math.ceil(maxX), height: Math.ceil(maxY)}
}
