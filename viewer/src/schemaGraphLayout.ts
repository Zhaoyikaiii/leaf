import type {SchemaOverview, SchemaPropertyInfo} from './mygo'

export interface SchemaSelfRelation {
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

export interface SchemaGraphNode {
  id: string
  noteCount: number
  ruleCount: number
  declared: boolean
  wildcard?: boolean
  isFolder?: boolean
  directories: string[]
  namingSummary: string[]
  layoutSummary: string[]
  requiredKeys: string[]
  requiredHeadings: string[]
  properties: SchemaPropertyInfo[]
  constraintCount: number
  selfRelations: SchemaSelfRelation[]
  hasNaming: boolean
  hasLayout: boolean
  hasConstraints: boolean
  hasRequiredHeadings: boolean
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
  path: string
  labelX: number
  labelY: number
}

export interface SchemaGraphLayout {
  mode: 'declared' | 'inferred'
  nodes: SchemaGraphNode[]
  edges: SchemaGraphEdge[]
  width: number
  height: number
}

export const NODE_W = 264
const GAP_X = 160
const GAP_Y = 40
const PAD = 48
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

function addUnique(list: string[], value?: string) {
  const trimmed = value?.trim()
  if (trimmed && !list.includes(trimmed)) list.push(trimmed)
}

function estimateCardHeight(node: SchemaGraphNode): number {
  if (node.wildcard) return 82
  let h = 42 // header
  h += 28 // directory bar
  let rows = 0
  if (node.namingSummary.length) rows++
  if (node.layoutSummary.length) rows++
  if (node.requiredKeys.length || node.requiredHeadings.length) rows++
  if (node.properties.length) rows += Math.min(3, node.properties.length)
  if (node.constraintCount > 0) rows++
  h += Math.max(1, rows) * 23 + 16
  if (node.selfRelations.length) h += 28 + Math.max(0, node.selfRelations.length - 1) * 20
  return Math.max(108, h)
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
      directories: [],
      namingSummary: [],
      layoutSummary: [],
      requiredKeys: [],
      requiredHeadings: [],
      properties: [],
      constraintCount: 0,
      selfRelations: [],
      hasNaming: false,
      hasLayout: false,
      hasConstraints: false,
      hasRequiredHeadings: false,
      x: 0,
      y: 0,
      w: NODE_W,
      h: 108,
    }
    map.set(id, node)
  } else if (declared) {
    node.declared = true
  }
  return node
}

export function buildSchemaGraph(overview: SchemaOverview): SchemaGraphLayout {
  const hasDeclared = overview.entities.length > 0 || overview.relations.length > 0
  const folderEntries = Object.entries(overview.folder_counts || {}).filter(([, c]) => c > 0)
  const inferredMode = !hasDeclared && folderEntries.length > 0

  const nodeMap = new Map<string, SchemaGraphNode>()
  const propSeen = new Map<string, Set<string>>()

  if (inferredMode) {
    const topFolders = folderEntries
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .slice(0, 12)
    for (const [dir, count] of topFolders) {
      const node = addNodeMeta(nodeMap, dir, false)
      node.isFolder = true
      node.noteCount = count
      node.directories.push(dir === '.' ? '.' : dir + '/**')
      for (const sub of (overview.folder_subdirs?.[dir] ?? []).slice(0, 4)) {
        addUnique(node.layoutSummary, sub)
      }
    }
  } else {
    for (const rule of overview.entities) {
      const node = addNodeMeta(nodeMap, rule.entity, true)
      node.ruleCount += 1
      if (rule.layout?.directories) addUnique(node.directories, rule.layout.directories)
      else if (rule.match_path) addUnique(node.directories, rule.match_path)
      else if (rule.scope_dir) addUnique(node.directories, rule.scope_dir + '/**')

      if (rule.naming) {
        node.hasNaming = true
        if (rule.naming.filename) addUnique(node.namingSummary, rule.naming.filename)
        if (rule.naming.filename_regex) addUnique(node.namingSummary, rule.naming.filename_regex)
        if (rule.naming.parent_dir_regex) addUnique(node.namingSummary, rule.naming.parent_dir_regex)
        if (rule.naming.unique_parent_prefix_regex) addUnique(node.namingSummary, rule.naming.unique_parent_prefix_regex)
      }
      if (rule.layout) {
        node.hasLayout = true
        for (const f of rule.layout.optional_files ?? []) addUnique(node.layoutSummary, f)
        for (const d of rule.layout.allowed_directories ?? []) addUnique(node.layoutSummary, d + '/')
      }
      if (rule.constraints?.length) {
        node.hasConstraints = true
        node.constraintCount += rule.constraints.length
      }
      if (rule.required_headings?.length) {
        node.hasRequiredHeadings = true
        for (const h of rule.required_headings) addUnique(node.requiredHeadings, h)
      }
      for (const k of rule.required_keys ?? []) addUnique(node.requiredKeys, k)

      const seen = propSeen.get(rule.entity) ?? new Set<string>()
      for (const p of rule.properties ?? []) {
        if (!seen.has(p.name)) {
          seen.add(p.name)
          node.properties.push(p)
        }
      }
      propSeen.set(rule.entity, seen)
    }

    for (const [entity, count] of Object.entries(overview.entity_counts || {})) {
      // Only surface fallback "note" in the ER blueprint if it's declared, has no other declared entities, or is referenced.
      if (entity === 'note' && !nodeMap.has('note') && nodeMap.size > 0) continue
      const node = addNodeMeta(nodeMap, entity, false)
      node.noteCount = count
    }

    // Attach note counts for declared entities.
    for (const node of nodeMap.values()) {
      if (node.id in (overview.entity_counts || {})) {
        node.noteCount = overview.entity_counts[node.id]
      }
    }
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
  const addRelation = (edge: RawEdge) => {
    if (edge.from === edge.to) {
      const node = addNodeMeta(nodeMap, edge.from, edge.declared, edge.from === WILDCARD_ID)
      const existing = node.selfRelations.find(r => r.relation === edge.relation)
      if (!existing) {
        node.selfRelations.push({
          relation: edge.relation,
          declared: edge.declared,
          count: edge.count,
          isHierarchy: edge.isHierarchy,
          acyclic: edge.acyclic,
          isSupersession: edge.isSupersession,
          exclusiveGroup: edge.exclusiveGroup,
          treeScope: edge.treeScope,
          description: edge.description,
        })
      } else {
        existing.count = Math.max(existing.count, edge.count)
        existing.declared = existing.declared || edge.declared
      }
      return
    }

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

  if (inferredMode) {
    const folderEdges = overview.folder_edges ?? []
    const typedPairs = new Set<string>()
    for (const fe of folderEdges) {
      if (!nodeMap.has(fe.from) || !nodeMap.has(fe.to)) continue
      if (fe.from === fe.to) {
        addRelation({
          from: fe.from,
          to: fe.to,
          relation: fe.relation,
          declared: false,
          count: fe.count,
          isHierarchy: false,
          acyclic: false,
          isSupersession: false,
        })
        continue
      }
      if (fe.relation !== 'links_to') {
        typedPairs.add(`${fe.from}\0${fe.to}`)
      }
    }
    const crossCandidates = folderEdges
      .filter(fe => fe.from !== fe.to && nodeMap.has(fe.from) && nodeMap.has(fe.to))
      .filter(fe => fe.relation !== 'links_to' || !typedPairs.has(`${fe.from}\0${fe.to}`))
      .sort((a, b) => Number(a.relation === 'links_to') - Number(b.relation === 'links_to') || b.count - a.count)
      .slice(0, 18)
    for (const fe of crossCandidates) {
      addRelation({
        from: fe.from,
        to: fe.to,
        relation: fe.relation,
        declared: false,
        count: fe.count,
        isHierarchy: false,
        acyclic: false,
        isSupersession: false,
      })
    }
    for (const node of nodeMap.values()) {
      node.selfRelations.sort((a, b) => Number(a.relation === 'links_to') - Number(b.relation === 'links_to') || b.count - a.count)
      if (node.selfRelations.length > 3) node.selfRelations = node.selfRelations.slice(0, 3)
    }
  } else {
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
            addRelation({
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

      const matches = (observedByRel.get(rel.name) ?? []).filter(
        e => (!froms || froms.includes(e.from)) && (!tos || tos.includes(e.to)),
      )
      if (matches.length) {
        for (const m of matches) {
          addNodeMeta(nodeMap, m.from, false)
          addNodeMeta(nodeMap, m.to, false)
          addRelation({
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
            addRelation({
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

    // Only include observed undeclared inter-entity relations (excluding plain body links_to) when entities exist.
    for (const obs of observed) {
      if (declaredRelNames.has(obs.relation) || obs.relation === 'links_to' || obs.from === obs.to) continue
      if (!nodeMap.has(obs.from) || !nodeMap.has(obs.to)) continue
      addRelation({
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
  }

  const nodes = [...nodeMap.values()]
  for (const n of nodes) {
    if (!inferredMode && n.id in (overview.entity_counts || {})) n.noteCount = overview.entity_counts[n.id]
    n.h = estimateCardHeight(n)
  }

  const rawEdges = [...edgeMap.values()]

  // Deterministic left-to-right layered placement: hierarchy parents on the left, children to the right.
  const rank = new Map<string, number>()
  const parentsOf = new Map<string, Set<string>>()
  const childrenOf = new Map<string, Set<string>>()
  for (const e of rawEdges) {
    if (!e.isHierarchy) continue
    const ps = parentsOf.get(e.from) ?? new Set<string>()
    ps.add(e.to)
    parentsOf.set(e.from, ps)
    const cs = childrenOf.get(e.to) ?? new Set<string>()
    cs.add(e.from)
    childrenOf.set(e.to, cs)
  }

  if (parentsOf.size > 0) {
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
    const maxRank = Math.max(0, ...rank.values())
    for (const n of nodes) {
      if (rank.has(n.id)) continue
      if (n.wildcard) {
        rank.set(n.id, maxRank + 1)
      } else {
        const linked = rawEdges.find(e => (e.from === n.id && rank.has(e.to)) || (e.to === n.id && rank.has(e.from)))
        if (linked) {
          const peer = linked.from === n.id ? linked.to : linked.from
          rank.set(n.id, Math.min(maxRank + 1, (rank.get(peer) ?? 0) + 1))
        } else {
          rank.set(n.id, 0)
        }
      }
    }
  } else {
    const degree = new Map<string, number>()
    for (const e of rawEdges) {
      degree.set(e.from, (degree.get(e.from) ?? 0) + 1)
      degree.set(e.to, (degree.get(e.to) ?? 0) + 1)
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
  const colHeights = sortedCols.map(c => {
    const list = columns.get(c)!
    return list.reduce((sum, n) => sum + n.h, 0) + Math.max(0, list.length - 1) * GAP_Y
  })
  const maxColHeight = Math.max(180, ...colHeights)

  sortedCols.forEach((colKey, colIdx) => {
    const colNodes = columns.get(colKey)!
    colNodes.sort((a, b) => Number(b.declared) - Number(a.declared) || b.noteCount - a.noteCount || a.id.localeCompare(b.id))
    const colH = colHeights[colIdx]
    let y = PAD + Math.round((maxColHeight - colH) / 2)
    const x = PAD + colIdx * (NODE_W + GAP_X)
    for (const node of colNodes) {
      node.x = x
      node.y = y
      y += node.h + GAP_Y
    }
  })

  // Route inter-entity edges cleanly with parallel curve separation.
  const pairGroups = new Map<string, RawEdge[]>()
  for (const e of rawEdges) {
    const pairKey = e.from <= e.to ? `${e.from}\0${e.to}` : `${e.to}\0${e.from}`
    const list = pairGroups.get(pairKey)
    if (list) list.push(e)
    else pairGroups.set(pairKey, [e])
  }

  const edges: SchemaGraphEdge[] = []
  for (const group of pairGroups.values()) {
    group.forEach((e, idx) => {
      const a = nodeMap.get(e.from)!
      const b = nodeMap.get(e.to)!
      const id = `${e.from}->${e.to}:${e.relation}`
      const acx = a.x + a.w / 2
      const acy = a.y + a.h / 2
      const bcx = b.x + b.w / 2
      const bcy = b.y + b.h / 2
      const dx = bcx - acx
      const dy = bcy - acy
      const horizontal = Math.abs(dx) >= Math.abs(dy)
      const offsetIndex = idx - (group.length - 1) / 2
      const spread = offsetIndex * 34

      let sx: number, sy: number, tx: number, ty: number
      let c1x: number, c1y: number, c2x: number, c2y: number

      if (horizontal) {
        const goRight = dx >= 0
        sx = goRight ? a.x + a.w : a.x
        tx = goRight ? b.x : b.x + b.w
        const portShift = Math.max(-28, Math.min(28, offsetIndex * 18))
        sy = acy + portShift
        ty = bcy + portShift
        const midX = (sx + tx) / 2
        c1x = midX
        c1y = sy + spread
        c2x = midX
        c2y = ty + spread
      } else {
        const goDown = dy >= 0
        sy = goDown ? a.y + a.h : a.y
        ty = goDown ? b.y : b.y + b.h
        const portShift = Math.max(-56, Math.min(56, offsetIndex * 28))
        sx = acx + portShift
        tx = bcx + portShift
        const midY = (sy + ty) / 2
        c1x = sx + spread
        c1y = midY
        c2x = tx + spread
        c2y = midY
      }

      const path = `M ${sx} ${sy} C ${c1x} ${c1y}, ${c2x} ${c2y}, ${tx} ${ty}`
      const labelX = 0.125 * sx + 0.375 * c1x + 0.375 * c2x + 0.125 * tx
      const labelY = 0.125 * sy + 0.375 * c1y + 0.375 * c2y + 0.125 * ty
      edges.push({...e, id, path, labelX, labelY})
    })
  }

  const width = Math.max(560, PAD * 2 + sortedCols.length * NODE_W + Math.max(0, sortedCols.length - 1) * GAP_X)
  const height = Math.max(320, PAD * 2 + maxColHeight)
  return {mode: inferredMode ? 'inferred' : 'declared', nodes, edges, width: Math.ceil(width), height: Math.ceil(height)}
}
