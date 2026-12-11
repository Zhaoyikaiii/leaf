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
  ['task', '任务']
])

export function nodeTypeLabel(type: string) {
  return nodeTypeLabels.get(type) ?? type
}
