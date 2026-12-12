export interface GlobalNode {
  path: string
  title: string
  node_type?: string
  status?: string
}
export interface GlobalEdge {
  source: string
  target: string
  relation: string
  is_hierarchy?: boolean
  tree_scope?: string
}
export interface GlobalData {
  nodes: GlobalNode[]
  edges: GlobalEdge[]
}

export function nodeTypeLabel(type: string) {
  return type === 'note' ? '笔记' : type
}

const palette = ['#259e81', '#4c88e9', '#ec9b39', '#9369d7', '#e97678', '#107965', '#cc68b3', '#de7e49', '#8caa46', '#30a7bb']

export function typeColor(key: string) {
  if (key === 'note' || !key) return '#30a7bb'
  let seed = 0
  for (const c of key) seed = (seed * 31 + c.charCodeAt(0)) >>> 0
  return palette[seed % palette.length]
}

export const nodeColor = (note: GlobalNode) => {
  if (note.node_type && note.node_type !== 'note') return typeColor(note.node_type)
  const slash = note.path.indexOf('/')
  return typeColor(slash > 0 ? note.path.slice(0, slash) : 'note')
}
export const format = (n: number) => n.toLocaleString('zh-CN')

// Current Leaf names the property entity. Older exports use node_type.
export function normalizeGraph(data: {nodes: (GlobalNode & {entity?: string})[]; edges: GlobalEdge[]}): GlobalData {
  return {nodes: data.nodes.map((n) => ({...n, node_type: n.entity || n.node_type || 'note'})), edges: data.edges}
}
