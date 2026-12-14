import {getLocale, tr} from './i18n.ts'
export interface GlobalNode { path: string; title: string; node_type?: string; status?: string }
export interface GlobalEdge { source: string; target: string; relation: string; is_hierarchy?: boolean; tree_scope?: string }
export interface GlobalData { nodes: GlobalNode[]; edges: GlobalEdge[] }

export const nodeTypeLabel = (type: string) => (type === 'note' ? tr('笔记') : type)
const palette = ['#0d9488', '#3b82f6', '#d97706', '#8b5cf6', '#e11d48', '#059669', '#c026d3', '#ea580c', '#65a30d', '#0284c7']

export function typeColor(key: string) {
  if (key === 'note' || !key) return '#0284c7'
  let seed = 0
  for (const c of key) seed = (seed * 31 + c.charCodeAt(0)) >>> 0
  return palette[seed % palette.length]
}
export const nodeColor = (note: GlobalNode) => {
  if (note.node_type && note.node_type !== 'note') return typeColor(note.node_type)
  const slash = note.path.indexOf('/')
  return typeColor(slash > 0 ? note.path.slice(0, slash) : 'note')
}
export const format = (n: number) => n.toLocaleString(getLocale())
export const normalizeGraph = (data: {nodes: (GlobalNode & {entity?: string})[]; edges: GlobalEdge[]}): GlobalData => ({
  nodes: data.nodes.map((n) => ({...n, node_type: n.entity || n.node_type || 'note'})),
  edges: data.edges,
})
