export interface GlobalNode {
  path: string
  title: string
  node_type?: string
}
export interface GlobalEdge {
  source: string
  target: string
  relation: string
}
export interface GlobalData {
  nodes: GlobalNode[]
  edges: GlobalEdge[]
}

const nodeTypeLabels = new Map([
  ['attachment', '附件资料'],
  ['book', '书籍与读书笔记'],
  ['clipping', '剪藏'],
  ['config', '配置'],
  ['evidence', '证据'],
  ['knowledge', '知识与课程'],
  ['moc', '导航索引'],
  ['note', '笔记'],
  ['project', '项目入口'],
  ['project_note', '项目笔记'],
  ['prompt', '提示词'],
  ['resume', '求职与面试'],
  ['rule', '规则'],
  ['task', '任务'],
])

export function nodeTypeLabel(type: string) {
  return nodeTypeLabels.get(type) ?? type
}

const colors = new Map([
  ['project_note', '#259e81'],
  ['knowledge', '#4c88e9'],
  ['evidence', '#ec9b39'],
  ['moc', '#9369d7'],
  ['clipping', '#e97678'],
  ['project', '#107965'],
  ['resume', '#cc68b3'],
  ['task', '#de7e49'],
  ['attachment', '#8093a8'],
  ['rule', '#4c73b7'],
  ['config', '#7c8b9e'],
  ['note', '#30a7bb'],
  ['book', '#b98251'],
  ['prompt', '#8caa46'],
])

export function typeColor(type: string) {
  if (colors.has(type)) return colors.get(type)!
  let seed = 0
  for (const c of type) seed = (seed * 31 + c.charCodeAt(0)) >>> 0
  return 'hsl(' + (seed % 360) + ' 55% 53%)'
}
export const nodeColor = (note: GlobalNode) => typeColor(note.node_type || 'note')
export const format = (n: number) => n.toLocaleString('zh-CN')

// Current Leaf names the property entity. Older exports use node_type.
export function normalizeGraph(data: {nodes: (GlobalNode & {entity?: string})[]; edges: GlobalEdge[]}): GlobalData {
  return {nodes: data.nodes.map((n) => ({...n, node_type: n.entity || n.node_type || 'note'})), edges: data.edges}
}
