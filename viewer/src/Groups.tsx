import {useEffect, useLayoutEffect, useRef, useState, type FormEvent} from 'react'
import {Icon} from './Icon'
import {Modal} from './Search'
import {CardPin} from './WalkLayer'
import {nodeColor, type GlobalNode} from './globalTypes'
import type {Walk} from './useWalk'
import './groups.css'

export type GroupAction = {type: 'new' | 'edit'} | {type: 'transfer'; path?: string}

const colors = [
  ['松绿', '#29a37b'],
  ['蓝色', '#558be0'],
  ['紫色', '#9869d6'],
  ['琥珀', '#de903b'],
  ['玫红', '#db6787'],
  ['青色', '#24a2b1'],
]

interface GroupProps {
  walk: Walk
  cards: Map<string, GlobalNode>
}

function GroupNotes({walk, cards, close}: GroupProps & {close: () => void}) {
  const pinned = walk.items.filter((card) => card.pinned).length
  const unpinned = walk.items.length - pinned
  function locate(path: string) {
    walk.open(path)
    close()
  }

  return (
    <div className="popover group-notes" id="group-notes" role="group" aria-label={'「' + walk.group.name + '」组内笔记'}>
      <header>
        <strong>组内笔记</strong>
        {!!walk.items.length && <small>双击定位</small>}
      </header>
      {!walk.items.length && <p>这个组还没有打开的笔记</p>}
      <ul>
        {walk.items.map((card, i) => {
          const {path, minimized} = card
          const note = cards.get(path)
          const title = note?.title || path
          const active = path === walk.active
          return (
            <li
              key={path}
              data-active={active}
              onKeyDown={(e) => {
                if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
                e.preventDefault()
                const row = e.currentTarget
                const next = e.key === 'ArrowDown' ? row.nextElementSibling : row.previousElementSibling
                next?.querySelector('button')?.focus()
              }}
            >
              <button
                className="group-note"
                autoFocus={active || (!walk.active && i === 0)}
                aria-current={active || undefined}
                title={title === path ? path : title + '\n' + path}
                onClick={(e) => {
                  // Keyboard and assistive technology activate buttons without a click count.
                  if (!e.detail) locate(path)
                  else e.currentTarget.focus({preventScroll: true})
                }}
                onDoubleClick={() => locate(path)}
              >
                <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
                <span>{title}</span>
                {active ? <small>当前</small> : minimized && <small>Dock</small>}
              </button>
              <CardPin walk={walk} card={card} title={title} />
              <button
                className="icon-button group-note-close"
                aria-label={'关闭 ' + title}
                title="关闭卡片"
                onClick={(e) => {
                  const row = e.currentTarget.parentElement!
                  const next = row.nextElementSibling ?? row.previousElementSibling
                  walk.close(path)
                  if (next) next.querySelector('button')?.focus({preventScroll: true})
                  else close()
                }}
              >
                <Icon name="close" />
              </button>
            </li>
          )
        })}
      </ul>
      {!!walk.items.length && (
        <footer>
          <button
            className="text-button"
            disabled={!unpinned}
            title={unpinned ? '关闭本组中未固定的 ' + unpinned + ' 张卡片，保留笔记文件' : '本组笔记已全部固定'}
            onClick={() => {
              walk.closeUnpinned()
              close()
            }}
          >
            关闭未固定的笔记（{unpinned}）
          </button>
          <small>已固定 {pinned} 篇</small>
        </footer>
      )}
    </div>
  )
}

export function GroupBar({
  walk,
  cards,
  show,
  expanded,
  setExpanded,
}: GroupProps & {
  show: (action: GroupAction) => void
  expanded: boolean
  setExpanded: (open: boolean) => void
}) {
  const {groups, group} = walk
  const list = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const [overflow, setOverflow] = useState(false)
  function selectGroup(id: string) {
    setExpanded(false)
    walk.selectGroup(id)
  }
  function closeNotes() {
    setExpanded(false)
    trigger.current?.focus({preventScroll: true})
  }
  useLayoutEffect(() => {
    const el = list.current!
    // The popover sits outside the scrolling tab strip so it isn't clipped.
    const heading = el.closest('.workspace-heading')!
    function align() {
      if (!expanded) return
      const left = trigger.current!.getBoundingClientRect().left - heading.getBoundingClientRect().left
      el.parentElement!.style.setProperty('--group-left', left + 'px')
    }
    function measure() {
      setOverflow(el.scrollWidth > el.clientWidth + 1)
      trigger.current?.parentElement?.scrollIntoView({inline: 'nearest', block: 'nearest'})
      align()
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    observer.observe(heading)
    el.addEventListener('scroll', align)
    return () => {
      observer.disconnect()
      el.removeEventListener('scroll', align)
    }
  }, [group.id, group.name, groups.length, walk.items.length, expanded])
  return (
    <nav
      className="group-bar"
      aria-label="工作组"
      onKeyDown={(e) => {
        if (expanded && e.key === 'Escape') {
          e.preventDefault()
          closeNotes()
        }
      }}
      onBlur={(e) => {
        if (expanded && e.relatedTarget && !e.currentTarget.contains(e.relatedTarget)) setExpanded(false)
      }}
    >
      <div
        className="group-tabs"
        ref={list}
        onWheel={(e) => {
          if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY
        }}
        onKeyDown={(e) => {
          if (
            e.metaKey ||
            e.altKey ||
            e.ctrlKey ||
            e.shiftKey ||
            !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)
          )
            return
          e.preventDefault()
          const i = groups.indexOf(group)
          const next =
            e.key === 'Home'
              ? 0
              : e.key === 'End'
                ? groups.length - 1
                : (i + (e.key === 'ArrowRight' ? 1 : -1) + groups.length) % groups.length
          selectGroup(groups[next].id)
          list.current!.querySelectorAll<HTMLButtonElement>('.group-select')[next]?.focus()
        }}
      >
        {groups.map((item, i) => {
          const current = item.id === group.id
          const total = item.walk.items.length
          return (
            <div className="group-tab" key={item.id} data-current={current}>
              <button
                className="group-select"
                ref={current ? trigger : undefined}
                aria-label={current ? '查看「' + item.name + '」组内笔记' : '切换到工作组「' + item.name + '」'}
                aria-current={current}
                aria-expanded={current ? expanded : undefined}
                aria-controls={current && expanded ? 'group-notes' : undefined}
                title={
                  item.name + ' · ' + total + ' 张卡片' + (current ? ' · 查看组内笔记' : i < 9 ? '   ⌥ ' + (i + 1) : '')
                }
                onClick={() => (current ? setExpanded(!expanded) : selectGroup(item.id))}
                onDoubleClick={() => show({type: 'edit'})}
              >
                <i style={{background: colors[item.color][1]}} />
                <span>{item.name}</span>
                {total > 0 && <small>{total}</small>}
                {current && <Icon name="down" />}
              </button>
              {current && (
                <button
                  className="icon-button group-edit"
                  title="工作组设置"
                  aria-label="工作组设置"
                  onClick={() => show({type: 'edit'})}
                >
                  <Icon name="more" />
                </button>
              )}
            </div>
          )
        })}
      </div>
      {expanded && <GroupNotes walk={walk} cards={cards} close={closeNotes} />}
      {overflow && (
        <label className="icon-button group-jump" title="所有工作组">
          <Icon name="down" />
          <select aria-label="所有工作组" value={group.id} onChange={(e) => selectGroup(e.target.value)}>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name} · {g.walk.items.length}
              </option>
            ))}
          </select>
        </label>
      )}
      <button className="group-add" aria-label="新建工作组" title="新建工作组" onClick={() => show({type: 'new'})}>
        <Icon name="plus" />
        {groups.length === 1 && <span>新建组</span>}
      </button>
    </nav>
  )
}

export function GroupDialog({
  action,
  walk,
  cards,
  close,
}: GroupProps & {
  action: GroupAction
  close: () => void
}) {
  const {group, groups, items} = walk
  const others = groups.filter((g) => g.id !== group.id)
  const [mode, setMode] = useState<GroupAction['type'] | 'delete'>(action.type)
  const editing = mode === 'edit',
    removing = mode === 'delete'
  const [target, setTarget] = useState(others[0]?.id || '')
  const [name, setName] = useState(editing ? group.name : '')
  const [color, setColor] = useState(editing ? group.color : groups.length % colors.length)
  const [paths, setPaths] = useState(() => new Set(action.type === 'transfer' && action.path ? [action.path] : []))
  const [copy, setCopy] = useState(false)
  const creating = mode === 'new' || (mode === 'transfer' && !target)
  const nameInput = useRef<HTMLInputElement>(null)
  useEffect(() => {
    nameInput.current?.focus()
    nameInput.current?.select()
  }, [editing, creating])
  const trimmed = name.trim()
  const issue =
    !creating && !editing
      ? ''
      : Array.from(trimmed).length > 32
        ? '名称最多 32 个字'
        : groups.some((g) => (!editing || g.id !== group.id) && g.name === trimmed)
          ? '这个名称已在使用，请换一个。'
          : ''
  const disabled =
    !removing && (((creating || editing) && (!trimmed || !!issue)) || (mode === 'transfer' && !paths.size))
  const title = removing ? '删除工作组' : editing ? '工作组设置' : creating ? '新建工作组' : '整理卡片'
  const submitLabel = removing
    ? '删除工作组'
    : editing
      ? '保存'
      : creating
        ? paths.size
          ? copy
            ? '创建并复制'
            : '创建并移动'
          : '创建并切换'
        : copy
          ? '复制并切换'
          : '移动并切换'
  const chosen = items.filter((c) => paths.has(c.path)).map((c) => c.path)
  function submit(e: FormEvent) {
    e.preventDefault()
    if (disabled) return
    if (removing) walk.removeGroup(group.id)
    else if (editing) walk.editGroup(group.id, trimmed, color)
    else if (creating) walk.createGroup(trimmed, color, chosen, copy)
    else walk.transfer(chosen, target, copy)
    close()
  }
  return (
    <Modal title={title} close={close} className="group-modal">
      <form
        onSubmit={submit}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && e.nativeEvent.isComposing) e.preventDefault()
        }}
      >
        <div className="modal-head">
          <h2>{title}</h2>
          <button type="button" className="icon-button" aria-label="关闭" onClick={close}>
            <Icon name="close" />
          </button>
        </div>
        {removing ? (
          <p className="group-warning">
            删除「{group.name}」会移除这个组的 {items.length} 张卡片、连线和访问记录。笔记文件和其他工作组都会保留。
          </p>
        ) : (
          <>
            {mode === 'transfer' && others.length > 0 && (
              <label className="group-target">
                目标工作组
                <select value={target} onChange={(e) => setTarget(e.target.value)}>
                  {others.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                  <option value="">＋ 新建工作组</option>
                </select>
              </label>
            )}
            {(creating || editing) && (
              <>
                <label className="path-field">
                  工作组名称
                  <input
                    ref={nameInput}
                    aria-label="工作组名称"
                    placeholder="例如，版本发布"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    aria-invalid={!!issue}
                  />
                  {issue && (
                    <span className="inline-error" role="alert">
                      {issue}
                    </span>
                  )}
                </label>
                <div role="group" aria-label="工作组颜色" className="group-colors">
                  {colors.map(([label, hex], i) => (
                    <button
                      key={hex}
                      type="button"
                      aria-label={label}
                      title={label}
                      aria-pressed={color === i}
                      style={{background: hex}}
                      onClick={() => setColor(i)}
                    >
                      {color === i && <Icon name="check" />}
                    </button>
                  ))}
                </div>
              </>
            )}
            {editing && items.length > 0 && (
              <button
                type="button"
                className="group-organize"
                onClick={() => {
                  setMode('transfer')
                  setName('')
                  setColor(groups.length % colors.length)
                }}
              >
                <Icon name="groups" />
                整理卡片<span>{items.length} 张</span>
                <Icon name="right" />
              </button>
            )}
            {!editing && items.length > 0 && (
              <section className="group-cards">
                <header>
                  <span>
                    {mode === 'new' ? '带入卡片' : '选择卡片'}{' '}
                    <small>
                      {paths.size} / {items.length}
                    </small>
                  </span>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setPaths(new Set(paths.size === items.length ? [] : items.map((c) => c.path)))}
                  >
                    {paths.size === items.length ? '取消全选' : '全选'}
                  </button>
                </header>
                <div className="group-checklist">
                  {items.map(({path, minimized}) => (
                    <label key={path} title={path}>
                      <input
                        type="checkbox"
                        checked={paths.has(path)}
                        onChange={(e) => {
                          const next = new Set(paths)
                          if (e.target.checked) next.add(path)
                          else next.delete(path)
                          setPaths(next)
                        }}
                      />
                      <span>{cards.get(path)?.title || path}</span>
                      {minimized && <small>Dock</small>}
                    </label>
                  ))}
                </div>
                {paths.size > 0 && (
                  <label className="group-copy">
                    <input type="checkbox" checked={copy} onChange={(e) => setCopy(e.target.checked)} />
                    <span>同时保留在「{group.name}」</span>
                  </label>
                )}
              </section>
            )}
          </>
        )}
        <div className="modal-actions">
          {editing && others.length > 0 && (
            <button className="text-button group-remove" type="button" onClick={() => setMode('delete')}>
              删除工作组
            </button>
          )}
          <button type="button" className="plain-button" onClick={() => (removing ? setMode('edit') : close())}>
            取消
          </button>
          <button className="primary-button" disabled={disabled} data-danger={removing}>
            {submitLabel}
          </button>
        </div>
      </form>
    </Modal>
  )
}
