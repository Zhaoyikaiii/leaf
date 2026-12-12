import {useMemo, useState} from 'react'
import {type GlobalNode, nodeTypeLabel, typeColor, format} from './globalTypes'
import {Icon} from './Icon'

interface Folder {
  name: string
  path: string
  count: number
  children: Map<string, Folder>
}
function directories(nodes: GlobalNode[]) {
  const root: Folder = {name: '全部笔记', path: '', count: nodes.length, children: new Map()}
  for (const node of nodes) {
    let group = root
    for (const name of node.path.split('/').slice(0, -1)) {
      const path = group.path + name + '/'
      let child = group.children.get(name)
      if (!child) {
        child = {name, path, count: 0, children: new Map()}
        group.children.set(name, child)
      }
      child.count++
      group = child
    }
  }
  return root
}
interface Props {
  nodes: GlobalNode[]
  folder: string
  select: (p: string) => void
  type: string
  setType: (name: string) => void
  local: boolean
}

export function Library({nodes, folder, select, type, setType, local}: Props) {
  const [all, setAll] = useState(false)
  const types = useMemo(() => {
    const counts = new Map<string, number>()
    for (const n of nodes) {
      const id = n.node_type || 'note'
      counts.set(id, (counts.get(id) || 0) + 1)
    }
    return [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [nodes])
  const root = useMemo(() => directories(nodes), [nodes])
  const [open, setOpen] = useState(new Set<string>())
  function branch(group: Folder) {
    const nested = group.children.size > 0
    const expanded = open.has(group.path)
    return (
      <li key={group.path}>
        <div className="folder-row" data-current={!local && folder === group.path}>
          {nested ? (
            <button
              className="folder-arrow"
              aria-expanded={expanded}
              aria-label={(expanded ? '收起' : '展开') + group.name}
              onClick={() => {
                const next = new Set(open)
                if (expanded) next.delete(group.path)
                else next.add(group.path)
                setOpen(next)
              }}
            >
              <Icon name={expanded ? 'down' : 'right'} />
            </button>
          ) : (
            <span className="folder-arrow" />
          )}
          <button
            className="folder-choice"
            aria-current={!local && folder === group.path ? 'true' : undefined}
            title={group.path}
            onClick={() => select(group.path)}
          >
            <Icon name={expanded ? 'folderOpen' : 'folder'} />
            <span>{group.name}</span>
            <small>{format(group.count)}</small>
          </button>
        </div>
        {expanded && nested && (
          <ul>{[...group.children.values()].sort((a, b) => a.name.localeCompare(b.name)).map(branch)}</ul>
        )}
      </li>
    )
  }
  return (
    <nav className="folders" aria-label="浏览知识库">
      <button
        className="all-notes"
        aria-current={!folder && !local && !type ? 'true' : undefined}
        onClick={() => select('')}
      >
        <Icon name="network" />
        <span>全部笔记</span>
        <small>{format(nodes.length)}</small>
      </button>
      {root.children.size > 0 && (
        <section>
          <h2>文件夹</h2>
          <ul>{[...root.children.values()].sort((a, b) => a.name.localeCompare(b.name)).map(branch)}</ul>
        </section>
      )}
      {!!types.length && (
        <section className="types">
          <h2>笔记类型{type && <button onClick={() => setType('')}>清除</button>}</h2>
          {types
            .filter(([name], i) => all || i < 6 || name === type)
            .map(([name, count]) => (
              <button
                className="type-choice"
                key={name}
                aria-pressed={type === name}
                onClick={() => setType(type === name ? '' : name)}
              >
                <i className="note-dot" style={{background: typeColor(name)}} />
                <span>{nodeTypeLabel(name)}</span>
                <small>{format(count)}</small>
              </button>
            ))}
          {types.length > 6 && (
            <button className="more-types" aria-expanded={all} onClick={() => setAll(!all)}>
              <Icon name="down" />
              {all ? '收起类型' : '显示全部 ' + types.length + ' 种类型'}
            </button>
          )}
        </section>
      )}
    </nav>
  )
}
