import {parse, stringify} from 'yaml'
import type {WorkflowAction, WorkflowEdge, WorkflowPoint, WorkflowRecord, WorkflowRule} from './mygo'
import {tr} from './i18n.ts'

export const nodeWidth = 206, nodeHeight = 88
export type Position = WorkflowPoint
export type Positions = Record<string, Position>
const actionTypes = ['scaffold', 'set_property', 'agent_prompt', 'exec'] as const
export type Block = 'trigger' | 'guard' | typeof actionTypes[number]
export type Action = WorkflowAction & {id: string}
export type Flow = Omit<WorkflowRule, 'actions' | 'ui'> & {
  actions: Action[]
  ui: {positions: Positions; edges: WorkflowEdge[]}
}
export type Draft = {max_depth?: number; workflows: Flow[]}

export type TraceSpan = {record: WorkflowRecord; children: TraceSpan[]}
export type WorkflowTrace = {
  causation_id: string; path: string; trigger: string; time: string
  total: number; failed: number; blocked: number; hints: number; planned: number; applied: number
  roots: TraceSpan[]
}

export function buildTraces(records: WorkflowRecord[]): WorkflowTrace[] {
  const groups = new Map<string, WorkflowRecord[]>()
  for (const [i, record] of records.entries()) {
    const key = record.causation_id || `legacy-${i}`
    const group = groups.get(key) ?? []
    group.push(record)
    // Move the trace to the end on each occurrence, even for interleaved events.
    groups.delete(key)
    groups.set(key, group)
  }
  return [...groups].reverse().map(([causation_id, group]) => {
    const root = group.find(r => !r.parent_id && r.depth === 0) ?? group[0]
    const trace: WorkflowTrace = {
      causation_id, path: root.path, trigger: root.trigger || '', time: root.time,
      total: group.length, failed: 0, blocked: 0, hints: 0, planned: 0, applied: 0, roots: [],
    }
    const spans = new Map<string, TraceSpan>()
    for (const record of group) {
      const span: TraceSpan = {record, children: []}
      // A cause always precedes its effects. Missing or forward links start
      // new roots, so even cyclic input cannot create a recursive tree.
      const parent = record.parent_id && spans.get(record.parent_id)
      if (parent) parent.children.push(span)
      else trace.roots.push(span)
      if (record.id) spans.set(record.id, span)
      switch (record.status) {
        case 'failed': trace.failed++; break
        case 'blocked': trace.blocked++; break
        case 'hint': trace.hints++; break
        case 'planned': trace.planned++; break
        case 'applied': trace.applied++; break
      }
    }
    return trace
  })
}

export const ids = (r: Flow) => [...(r.trigger.entity ? ['trigger'] : []), ...(r.guard ? ['guard'] : []), ...r.actions.map(a => a.id)]
export const start = (r: Flow) => r.guard ? 'guard' : 'trigger'
export function freshID(prefix: string, existing: string[]) {
  let n = 1
  while (existing.includes(prefix + '-' + n)) n++
  return prefix + '-' + n
}

// Each input has one prerequisite. Reconnecting it replaces the old wire.
export function connect(r: Flow, from: string, to: string): WorkflowEdge[] | null {
  if (!ids(r).includes(from) || !ids(r).includes(to) || to === 'trigger' || (r.guard && (from === 'trigger') !== (to === 'guard'))) return null
  const parents = new Map(r.ui.edges.map(e => [e.to, e.from]))
  const seen = new Set([to])
  for (let p: string | undefined = from; p; p = parents.get(p)) {
    if (seen.has(p)) return null
    seen.add(p)
  }
  return [...r.ui.edges.filter(e => e.to !== to), {from, to}]
}

export function layout(r: Flow): Positions {
  const positions = new Map<string, Position>(), placed = new Set<string>()
  const children = new Map<string, string[]>()
  for (const {from, to} of r.ui.edges) {
    if (!children.has(from)) children.set(from, [])
    children.get(from)!.push(to)
  }
  let row = 0
  function place(id: string, depth: number) {
    if (placed.has(id)) return
    placed.add(id)
    const top = row
    for (const child of children.get(id) || []) place(child, depth + 1)
    if (row === top) row++
    positions.set(id, {x: 36 + depth * (nodeWidth + 70), y: 40 + ((top + row - 1) / 2) * (nodeHeight + 42)})
  }
  for (const id of ids(r)) place(id, 0)
  return Object.fromEntries(positions)
}

// Preserve manually arranged nodes when a new block is added. Insert a
// condition between the trigger and its children without stacking the cards.
export function placeBlock(flow: Flow, id: string, point?: Position): Positions {
  const positions = {...flow.ui.positions}
  if (point) return {...positions, [id]: point}
  const parent = flow.ui.edges.find(e => e.to === id)?.from
  const origin = parent && positions[parent]
  const step = nodeWidth + 70
  const pos = origin ? {x: origin.x + step, y: origin.y} : {x: 36, y: 40}
  if (id === 'guard' && origin) {
    for (const [key, p] of Object.entries(positions)) if (p.x > origin.x) positions[key] = {...p, x: p.x + step}
  }
  while (Object.values(positions).some(p => Math.abs(p.x - pos.x) < nodeWidth + 16 && Math.abs(p.y - pos.y) < nodeHeight + 16)) pos.y += nodeHeight + 42
  return {...positions, [id]: pos}
}

const actionID = (a: WorkflowAction, i: number) => a.id || 'action-' + (i + 1)

export function toFlow(raw: WorkflowRule): Flow {
  const actions = raw.actions.map((a, i) => ({...a, id: actionID(a, i)}))
  const edges = raw.ui?.edges ?? [
    ...(raw.guard ? [{from: 'trigger', to: 'guard'}] : []),
    ...actions.map(a => ({from: raw.guard ? 'guard' : 'trigger', to: a.id})),
  ]
  const rule = {...raw, actions, ui: {edges, positions: {}}}
  rule.ui.positions = {...layout(rule), ...raw.ui?.positions}
  return rule
}

export function removeNode(r: Flow, id: string): Flow {
  const positions = {...r.ui.positions}
  delete positions[id]
  const edges = r.ui.edges.filter(e => e.to !== id && (id === 'guard' || e.from !== id))
    .map(e => id === 'guard' && e.from === 'guard' ? {...e, from: 'trigger'} : e)
  return {...r, ...(id === 'trigger' && {trigger: {entity: ''}}), ...(id === 'guard' && {guard: undefined}),
    actions: r.actions.filter(a => a.id !== id), ui: {edges, positions}}
}

export function readDraft(source: string): Draft {
  const doc = parse(source, {maxAliasCount: 30})
  const invalid = () => Error(tr('请检查工作流的 ID、触发器、动作和连线'))
  const isObject = (value: unknown): value is object => value !== null && typeof value === 'object' && !Array.isArray(value)
  const scalarFields = (value: unknown, nested: string[] = []) => isObject(value)
    && Object.entries(value).every(([key, v]) => nested.includes(key) || ['boolean', 'string', 'number'].includes(typeof v))
  if (!Array.isArray(doc?.workflows)) throw Error(tr('请提供 workflows 列表'))
  for (const r of doc.workflows) {
    if (!scalarFields(r, ['trigger', 'actions', 'guard', 'ui']) || !scalarFields(r.trigger) || (r.guard && !scalarFields(r.guard))
      || typeof r.id !== 'string' || typeof r.trigger?.entity !== 'string' || !Array.isArray(r.actions)
      || (r.ui !== undefined && !isObject(r.ui)) || (r.ui?.positions !== undefined && !isObject(r.ui.positions))
      || Object.values(r.ui?.positions ?? {}).some(p => !Number.isFinite((p as Position)?.x) || !Number.isFinite((p as Position)?.y))
      || (r.ui?.edges != null && (!Array.isArray(r.ui.edges) || r.ui.edges.some((e: WorkflowEdge) => !e?.from || !e?.to)))) {
      throw invalid()
    }
    const seen = new Set(['trigger', 'guard'])
    for (const [i, a] of r.actions.entries()) {
      if (!scalarFields(a, ['properties']) || !actionTypes.includes(a.type) || (a.properties && !scalarFields(a.properties))
        || (a.id !== undefined && typeof a.id !== 'string')) throw invalid()
      const id = actionID(a, i)
      if (seen.has(id)) throw invalid()
      seen.add(id)
    }
  }
  return {...doc, workflows: doc.workflows.map(toFlow)}
}
export const writeDraft = (draft: Draft) => stringify(draft, {lineWidth: 0})

export function fitView(positions: Positions, width: number, height: number) {
  const points = Object.values(positions)
  if (!points.length) return {x: 0, y: 0, zoom: 1}
  const xs = points.map(p => p.x), ys = points.map(p => p.y), x = Math.min(...xs), y = Math.min(...ys)
  const w = Math.max(...xs) + nodeWidth - x, h = Math.max(...ys) + nodeHeight - y
  const zoom = Math.max(0.1, Math.min(1, (width - 68) / w, (height - 132) / h))
  return {x: (width - w * zoom) / 2 - x * zoom, y: (height - h * zoom) / 2 - y * zoom, zoom}
}
