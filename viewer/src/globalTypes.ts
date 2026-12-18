import {getLocale, tr} from './i18n.ts'
export interface GlobalNode { path: string; title: string; node_type?: string; status?: string }
export interface GlobalEdge { source: string; target: string; relation: string; is_hierarchy?: boolean; tree_scope?: string }
export interface GlobalData { nodes: GlobalNode[]; edges: GlobalEdge[] }

export const nodeTypeLabel = (type: string) => (type === 'note' ? tr('笔记') : type)
// Color slots are stable across theme changes so cached layouts can be reused.
export const nodeColors = Array.from({length: 10}, (_, i) => `--node-${i}`)

function typeIndex(key: string) {
  if (key === 'note' || !key) return nodeColors.length - 1
  let seed = 0
  for (const c of key) seed = (seed * 31 + c.charCodeAt(0)) >>> 0
  return seed % nodeColors.length
}
export const nodeColorIndex = (note: GlobalNode) => {
  if (note.node_type && note.node_type !== 'note') return typeIndex(note.node_type)
  const slash = note.path.indexOf('/')
  return typeIndex(slash > 0 ? note.path.slice(0, slash) : 'note')
}
const cssColor = (index: number) => `var(${nodeColors[index]})`
export const nodeColor = (note: GlobalNode) => cssColor(nodeColorIndex(note))
export const typeColor = (key: string) => cssColor(typeIndex(key))
export const format = (n: number) => n.toLocaleString(getLocale())
export const normalizeGraph = (data: {nodes: (GlobalNode & {entity?: string})[]; edges: GlobalEdge[]}): GlobalData => ({
  nodes: data.nodes.map((n) => ({...n, node_type: n.entity || n.node_type || 'note'})),
  edges: data.edges,
})
