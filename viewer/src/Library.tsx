import {memo, useMemo, useState, type KeyboardEvent} from 'react'
import {type GlobalNode, type GlobalData, nodeTypeLabel, typeColor, format} from './globalTypes'
import {Icon} from './Icon'
import {NoteList} from './NoteList'
import './sidebar.css'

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
  visible: GlobalData
  active: string | null
  openNote: (path: string) => void
  focus: (path: string) => void
  filtered: boolean
}

const names = new Intl.Collator('zh-CN', {numeric: true})

function navigateFolders(e: KeyboardEvent<HTMLElement>) {
  if (e.nativeEvent.isComposing || e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return
  if (!(e.target instanceof HTMLButtonElement)) return
  const row = e.target.closest('.folder-row')
  if (row && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
    const arrow = row.querySelector<HTMLButtonElement>('button.folder-arrow')
    const right = e.key === 'ArrowRight'
    if (arrow && right !== (arrow.getAttribute('aria-expanded') === 'true')) arrow.click()
    else {
      const parent = row.parentElement!.parentElement!
      const next = right ? row.nextElementSibling : parent.previousElementSibling
      next?.querySelector<HTMLButtonElement>('.folder-choice')?.focus()
    }
    e.preventDefault()
  } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(.folder-arrow)'))
    const index = buttons.indexOf(row?.querySelector('.folder-choice') ?? e.target)
    buttons[index + (e.key === 'ArrowDown' ? 1 : -1)]?.focus()
    e.preventDefault()
  }
}

export const Library = memo(function Library({
  nodes,
  folder,
  select,
  type,
  setType,
  local,
  visible,
  active,
  openNote,
  focus,
  filtered,
}: Props) {
  const [showFolders, setShowFolders] = useState(true)
  const [showTypes, setShowTypes] = useState(false)
  const types = useMemo(() => {
    const counts = new Map<string, number>()
    for (const n of nodes) {
      const id = n.node_type || 'note'
      counts.set(id, (counts.get(id) || 0) + 1)
    }
    return [...counts].sort((a, b) => b[1] - a[1] || names.compare(a[0], b[0]))
  }, [nodes])
  const root = useMemo(() => directories(nodes), [nodes])
  const [open, setOpen] = useState(() => new Set([...folder.matchAll(/\//g)].map((m) => folder.slice(0, m.index + 1))))
  function children(group: Folder) {
    return <ul>{[...group.children.values()].sort((a, b) => names.compare(a.name, b.name)).map(branch)}</ul>
  }
  function branch(group: Folder) {
    const nested = group.children.size > 0
    const expanded = nested && open.has(group.path)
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
        {expanded && children(group)}
      </li>
    )
  }
  return (
    <div className="sidebar-browser">
      <nav className="folders" aria-label="浏览知识库" onKeyDown={navigateFolders}>
        <button
          className="all-notes"
          aria-current={!folder && !local && !filtered && !type ? 'true' : undefined}
          onClick={() => select('')}
        >
          <Icon name="layers" />
          <span>全部笔记</span>
          <small>{format(nodes.length)}</small>
        </button>
        {root.children.size > 0 && (
          <section>
            <h2>
              <button
                className="sidebar-disclosure"
                aria-expanded={showFolders}
                onClick={() => setShowFolders(!showFolders)}
              >
                <Icon name={showFolders ? 'down' : 'right'} />
                文件夹
              </button>
            </h2>
            {showFolders && children(root)}
          </section>
        )}
        {!!types.length && (
          <section className="types">
            <h2>
              <button className="sidebar-disclosure" aria-expanded={showTypes} onClick={() => setShowTypes(!showTypes)}>
                <Icon name={showTypes ? 'down' : 'right'} />
                笔记类型
              </button>
              {type && (
                <button
                  className="sidebar-clear"
                  title="清除类型筛选"
                  aria-label={'清除类型筛选 · ' + nodeTypeLabel(type)}
                  onClick={() => setType('')}
                >
                  <span>{nodeTypeLabel(type)}</span>
                  <Icon name="close" />
                </button>
              )}
            </h2>
            {showTypes && (
              <ul>
                {types.map(([name, count]) => (
                  <li key={name}>
                    <button
                      className="type-choice"
                      aria-pressed={type === name}
                      onClick={() => setType(type === name ? '' : name)}
                    >
                      <i className="note-dot" style={{background: typeColor(name)}} />
                      <span>{nodeTypeLabel(name)}</span>
                      <small>{format(count)}</small>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
      </nav>
      <NoteList
        {...visible}
        active={active}
        openNote={openNote}
        focus={focus}
        filtered={filtered || !!folder || local}
      />
    </div>
  )
})
