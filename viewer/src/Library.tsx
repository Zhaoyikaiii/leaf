import {useEffect, memo, useMemo, useState, type KeyboardEvent} from 'react'
import {type GlobalNode, type GlobalData, nodeTypeLabel, typeColor, format} from './globalTypes'
import {Icon} from './Icon'
import {NoteList} from './NoteList'
import './sidebar.css'
import {useDesk} from './desk'
import {native} from './api'
import type {SchemaView} from './vault'

interface Folder {
  name: string
  path: string
  count: number
  children: Map<string, Folder>
}
function directories(nodes: GlobalNode[], folders: string[]) {
  const root: Folder = {name: '全部笔记', path: '', count: nodes.length, children: new Map()}
  for (const node of [...nodes, ...folders.map((path) => ({path}))]) {
    let group = root
    for (const name of node.path.split('/').slice(0, -1)) {
      const path = group.path + name + '/'
      let child = group.children.get(name)
      if (!child) {
        child = {name, path, count: 0, children: new Map()}
        group.children.set(name, child)
      }
      if (!node.path.endsWith('/')) child.count++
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
  openView: (view: SchemaView) => void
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
  openView,
}: Props) {
  const [showViews, setShowViews] = useState(true)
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
  const desk = useDesk()
  const root = useMemo(() => directories(nodes, desk.info.folders), [nodes, desk.info.folders])
  const [menu, setMenu] = useState<{x: number; y: number; path: string; folder: boolean}>()
  useEffect(() => {
    if (!menu) return
    const close = () => setMenu(undefined)
    const key = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') close()
    }
    window.addEventListener('click', close)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('click', close)
      window.removeEventListener('keydown', key)
    }
  }, [menu])
  function context(e: React.MouseEvent, path: string, folder = false) {
    if (!native) return
    e.preventDefault()
    setMenu({path, folder, x: Math.min(e.clientX, innerWidth - 190), y: Math.min(e.clientY, innerHeight - 215)})
  }
  function drop(folder: string) {
    return {
      onDragOver: (e: React.DragEvent) => {
        if (e.dataTransfer.types.includes('application/x-leaf-note')) e.preventDefault()
      },
      onDrop: (e: React.DragEvent) => {
        const path = e.dataTransfer.getData('application/x-leaf-note')
        if (!native || !nodes.some((n) => n.path === path)) return
        e.preventDefault()
        const to = folder + path.split('/').at(-1)
        if (to !== path) desk.file('move', path, to)
      },
    }
  }

  const [open, setOpen] = useState(() => new Set([...folder.matchAll(/\//g)].map((m) => folder.slice(0, m.index + 1))))
  function children(group: Folder) {
    return <ul>{[...group.children.values()].sort((a, b) => names.compare(a.name, b.name)).map(branch)}</ul>
  }
  function branch(group: Folder) {
    const nested = group.children.size > 0
    const expanded = nested && open.has(group.path)
    return (
      <li key={group.path}>
        <div
          className="folder-row"
          {...drop(group.path)}
          onContextMenu={(e) => context(e, group.path.slice(0, -1), true)}
          data-current={!local && folder === group.path}
        >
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
      {native && desk.root && (
        <div className="new-actions">
          <button className="plain-button" onClick={() => desk.file('create', folder)}>
            <Icon name="plus" />
            新建笔记
          </button>
          <button className="plain-button" onClick={() => desk.file('mkdir', folder)}>
            新建文件夹
          </button>
        </div>
      )}
      {menu && (
        <div className="file-menu" role="menu" style={{left: menu.x, top: menu.y}}>
          {menu.folder ? (
            <>
              <button onClick={() => desk.file('create', menu.path + '/')}>在此新建笔记</button>
              <button onClick={() => desk.file('mkdir', menu.path + '/')}>新建子文件夹</button>
              <button onClick={() => desk.file('folder', menu.path)}>重命名或移动文件夹</button>
            </>
          ) : (
            <>
              <button onClick={() => desk.file('move', menu.path)}>重命名或移动</button>
              <button onClick={() => desk.file('archive', menu.path)}>归档</button>
              <button className="danger" onClick={() => desk.file('trash', menu.path)}>
                移入回收站
              </button>
            </>
          )}
        </div>
      )}
      <nav className="folders" aria-label="浏览知识库" onKeyDown={navigateFolders}>
        <button
          className="all-notes"
          {...drop('')}
          aria-current={!folder && !local && !filtered && !type ? 'true' : undefined}
          onClick={() => select('')}
        >
          <Icon name="layers" />
          <span>全部笔记</span>
          <small>{format(nodes.length)}</small>
        </button>
        {desk.info.views_error && <p className="inline-error" role="alert">{desk.info.views_error}</p>}
        {!!desk.info.views.length && (
          <section className="quick-views">
            <h2>
              <button
                className="sidebar-disclosure"
                aria-expanded={showViews}
                onClick={() => setShowViews(!showViews)}
              >
                <Icon name={showViews ? 'down' : 'right'} />
                快捷视图
              </button>
            </h2>
            {showViews && (
              <ul>
                {desk.info.views.map((v) => (
                  <li key={v.name}>
                    <button
                      className="view-choice"
                      title={v.description || v.name}
                      onClick={() => openView(v)}
                    >
                      <Icon name="funnel" />
                      <span>{v.name}</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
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
        {types.length > 1 && (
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
        context={context}
        active={active}
        openNote={openNote}
        focus={focus}
        filtered={filtered || !!folder || local}
      />
    </div>
  )
})
