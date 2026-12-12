import {useState, useMemo} from 'react'
import {nodeColor, nodeTypeLabel, format, type GlobalData} from './globalTypes'
import {Icon} from './Icon'

type Key = 'title' | 'node_type' | 'links'
export function NoteList({
  nodes,
  edges,
  selected,
  select,
  focus,
}: GlobalData & {
  selected: string | null
  select: (p: string) => void
  focus: (p: string) => void
}) {
  const [sort, setSort] = useState<{key: Key; reverse: boolean}>({key: 'links', reverse: true})
  const [limit, setLimit] = useState(150)
  const items = useMemo(() => {
    const counts = new Map<string, number>()
    for (const e of edges) for (const id of [e.source, e.target]) counts.set(id, (counts.get(id) ?? 0) + 1)
    const rows = nodes.map((n) => ({
      ...n,
      links: counts.get(n.path) || 0,
      color: nodeColor(n),
      node_type: nodeTypeLabel(n.node_type || 'note'),
    }))
    const cmp = new Intl.Collator('zh-CN', {numeric: true})
    return rows.sort((a, b) => {
      const c = sort.key === 'links' ? a.links - b.links : cmp.compare(a[sort.key], b[sort.key])
      return (sort.reverse ? -c : c) || cmp.compare(a.path, b.path)
    })
  }, [nodes, edges, sort])
  const head = (key: Key, label: string) => (
    <button onClick={() => setSort({key, reverse: sort.key === key ? !sort.reverse : key === 'links'})}>
      {label}
      {key === sort.key && <span aria-label={sort.reverse ? '降序' : '升序'}>{sort.reverse ? '↓' : '↑'}</span>}
    </button>
  )
  return (
    <section className="graph-list" aria-label="笔记列表">
      <div className="list-head">
        {head('title', '笔记')}
        {head('node_type', '类型')}
        {head('links', '关联数')}
      </div>
      {items.slice(0, limit).map((n) => (
        <div className="list-row" key={n.path} data-selected={selected === n.path}>
          <button onClick={() => select(n.path)} onDoubleClick={() => focus(n.path)} title={n.path}>
            <span>
              <i className="note-dot" style={{background: n.color}} />
              <strong>{n.title || n.path}</strong>
              <small>{n.path}</small>
            </span>
            <span>{n.node_type}</span>
            <span>{format(n.links)}</span>
          </button>
          <button className="icon-button" title="查看局部图" aria-label="查看局部图" onClick={() => focus(n.path)}>
            <Icon name="focus" />
          </button>
        </div>
      ))}
      {limit < items.length && (
        <button className="text-button load-more" onClick={() => setLimit((n) => n + 150)}>
          显示更多（剩余 {format(items.length - limit)}）
        </button>
      )}
    </section>
  )
}
