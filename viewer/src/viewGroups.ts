import type {GlobalData} from './globalTypes'
import type {ViewRule} from './mygo'

export interface ViewGroup {
  path: string
  title: string
  members: Set<string>
}

// 仅统计经过共享查询和时间筛选的笔记。名称相同的上级用完整路径区分。
export function viewGroups(data: GlobalData, paths: Set<string> | undefined, rule?: ViewRule): ViewGroup[] | undefined {
  if (!paths?.size || !rule?.ancestors || !rule.tree_scope || rule.q) return
  const groups = new Map<string, Set<string>>()
  for (const edge of data.edges) {
    if (!edge.is_hierarchy || edge.tree_scope !== rule.tree_scope || !paths.has(edge.source)) continue
    if (rule.relation && edge.relation !== rule.relation) continue
    let members = groups.get(edge.target)
    if (!members) {
      members = new Set()
      groups.set(edge.target, members)
    }
    members.add(edge.source)
  }
  const labels = new Map(data.nodes.map(n => [n.path, n.title]))
  const titles = new Set<string>(), repeated = new Set<string>()
  for (const path of groups.keys()) {
    const title = labels.get(path) || path
    if (titles.has(title)) repeated.add(title)
    titles.add(title)
  }
  return [...groups].sort(([a], [b]) => b.localeCompare(a, 'zh-CN', {numeric: true})).map(([path, members]) => {
    const title = labels.get(path) || path
    return {path, members, title: repeated.has(title) ? title + ' · ' + path : title}
  })
}
