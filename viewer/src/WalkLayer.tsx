import {memo, useCallback, useEffect, useMemo, useRef, useState, type PointerEvent, type RefObject} from 'react'
import {CardContent, type Connections} from './CardContent'
import {AgentCard} from './AgentCard'
import {Icon} from './Icon'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {connector} from './boardGeometry'
import type {Card, Group, Walk} from './useWalk'
import type {AgentController} from './useAgentCards'
import './walk.css'

export interface Board {
  walk: Walk
  cards: Map<string, GlobalNode>
  links: Connections
  revision: number
  search: () => void
  local: (path: string) => void
  create: (point?: {x: number; y: number}) => void
  organize: (path: string) => void
  agents?: AgentController
  openSettings?: () => void
}

// The dock wraps above the tools in narrow windows. Measure actual controls
// only when framing a card, never in the pan/zoom animation.
export function readingArea(plot: Element, cardWidth: number) {
  const {clientHeight: height, clientWidth: width} = plot
  // Keep the top-right outline toggle clear of the close and resize controls
  // even on first open, before the note's headings have loaded.
  const top = width - cardWidth < 144 ? 72 : plot.parentElement?.querySelector('.scope-tools') ? 58 : 22
  let bottom = height - 78
  for (const panel of plot.querySelectorAll<HTMLElement>('.dock-space,.minimap')) {
    if (!panel.offsetHeight) continue
    if (panel.offsetLeft > (width + cardWidth) / 2 + 10) continue
    bottom = Math.min(bottom, panel.offsetTop - 14)
  }
  return {height: Math.max(80, bottom - top), bottom}
}

const Content = memo(CardContent)

export function CardPin({walk, card, title}: {walk: Walk; card: Card; title: string}) {
  const label = card.pinned ? '取消固定' : '固定'
  return (
    <button
      className="icon-button card-pin"
      aria-label={label + ' ' + title}
      aria-pressed={!!card.pinned}
      title={card.pinned ? label : '固定笔记，批量关闭时保留'}
      onClick={() => walk.togglePin(card.path)}
    >
      <Icon name="pin" />
    </button>
  )
}

function noteAIPrompts(title: string, path: string, selection: string) {
  const ref = `《${title}》（${path}）`
  const items: {id: string; label: string; desc: string; prompt?: string}[] = []
  if (selection) {
    const clipped = selection.length > 36 ? selection.slice(0, 36) + '…' : selection
    const body = selection.length > 1500 ? selection.slice(0, 1500) + '…' : selection
    items.push({
      id: 'selection',
      label: '解释选中内容',
      desc: `「${clipped}」`,
      prompt: `请结合笔记 ${ref} 的上下文（先用 Leaf MCP 读取该笔记），帮我通俗解释下面这段选中内容，并说明它在这篇笔记里的作用：\n\n> ${body.replace(/\n/g, '\n> ')}`,
    })
  }
  items.push(
    {
      id: 'explain',
      label: '通俗解释这篇笔记',
      desc: '讲清背景、核心观点与结论',
      prompt: `请用 Leaf MCP 读取笔记 ${ref}，用清晰通俗的语言帮我解释它的背景、核心观点和关键结论，把里面的专业术语或隐含前提一并说明白。`,
    },
    {
      id: 'teach',
      label: '一步步教我理解',
      desc: '由浅入深拆解 + 类比举例',
      prompt: `请先用 Leaf MCP 读取笔记 ${ref} 及其关键前置/关联笔记，作为导师由浅入深、分步骤教我彻底理解这篇内容：先给直觉和类比，再讲核心机制与细节，最后出 1～2 个小问题检验我的理解。`,
    },
    {
      id: 'context',
      label: '梳理结构与关联脉络',
      desc: '结合图谱邻居讲清上下游关系',
      prompt: `请用 Leaf MCP 读取笔记 ${ref} 并调用 inspect_graph 查看它的关联笔记，帮我梳理这篇笔记的知识结构、前置依赖以及它在整个知识库中的位置。`,
    },
    {
      id: 'summary',
      label: '提炼要点与待办',
      desc: '快速抓取核心结论和下一步',
      prompt: `请用 Leaf MCP 读取笔记 ${ref}，帮我提炼成结构化的核心要点、关键决策与待跟进事项。`,
    },
    {
      id: 'ask',
      label: '围绕这篇笔记自由提问…',
      desc: '在旁边打开 AI 伴读卡片',
    }
  )
  return items
}

function Sheet({board, card, active}: {board: Board; card: Card; active: boolean}) {
  const {walk, links, revision, cards} = board
  const {path, x, y, w, h} = card
  const note = cards.get(path)
  const drag = useRef<{x: number; y: number; scale: number; card: Card; resize: boolean} | null>(null)
  const sheetRef = useRef<HTMLElement>(null)
  const [aiMenuOpen, setAiMenuOpen] = useState(false)
  const [selection, setSelection] = useState('')
  const open = useCallback((to: string) => walk.open(to, path), [walk.open, path])
  useEffect(() => {
    if (!aiMenuOpen) return
    const dismiss = (e: globalThis.PointerEvent) => {
      if (!(e.target as Element)?.closest('.card-ai-menu,.card-ai-btn')) setAiMenuOpen(false)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setAiMenuOpen(false)
    }
    document.addEventListener('pointerdown', dismiss)
    window.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', dismiss)
      window.removeEventListener('keydown', onKey)
    }
  }, [aiMenuOpen])
  function toggleSize(element: HTMLElement) {
    const viewport = element.closest('.global-plot')!
    const width = Math.min(1120, Math.max(282, viewport.clientWidth - 48))
    walk.toggleSize(path, width, Math.max(224, readingArea(viewport, width).height))
  }
  // A parked note restored on startup doesn't need a document request until
  // it opens. After that keep it mounted so tabs and scroll positions survive.
  const [visited, setVisited] = useState(!card.minimized)
  if (!visited) {
    if (card.minimized) return null
    setVisited(true)
  }
  const sizeLabel = card.originalSize ? '还原大小' : '展开阅读'
  function down(e: PointerEvent<HTMLDivElement>, resize = false) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button')) return
    e.preventDefault()
    const target = e.currentTarget
    target.setPointerCapture(e.pointerId)
    drag.current = {
      x: e.clientX,
      y: e.clientY,
      card,
      scale: target.getBoundingClientRect().width / target.offsetWidth,
      resize,
    }
  }
  function move(e: PointerEvent<HTMLDivElement>) {
    const d = drag.current
    if (!d || !e.currentTarget.hasPointerCapture(e.pointerId)) return
    const dx = (e.clientX - d.x) / d.scale,
      dy = (e.clientY - d.y) / d.scale,
      c = d.card
    walk.change(
      path,
      d.resize
        ? {...c, w: Math.max(276, Math.min(1440, c.w + dx)), h: Math.max(224, Math.min(1600, c.h + dy))}
        : {...c, x: c.x + dx, y: c.y + dy}
    )
  }
  const handle = {
    onPointerMove: move,
    onLostPointerCapture: () => {
      drag.current = null
    },
  }
  return (
    <article
      ref={sheetRef}
      className="walk-card"
      aria-label={note?.title || path}
      data-active={active}
      data-expanded={!!card.originalSize}
      hidden={!!card.minimized}
      style={{width: w, height: h, transform: 'translate(' + x + 'px,' + y + 'px)'}}
      onPointerDownCapture={(e) => {
        if (board.agents?.activeId) board.agents.activate('')
        if (!active && !(e.target as Element).closest('.card-handle button,.card-ai-menu')) walk.activate(path)
      }}
      onFocusCapture={(e) => {
        if (board.agents?.activeId) board.agents.activate('')
        if (!active && !(e.target as Element).closest('.card-handle button,.card-ai-menu')) walk.activate(path)
      }}
    >
      <button className="open-sheet" aria-label="放大阅读" onClick={() => walk.open(path)} />
      <div
        className="card-handle"
        onPointerDown={(e) => down(e)}
        {...handle}
        onDoubleClick={(e) => {
          if (!(e.target as Element).closest('button')) toggleSize(e.currentTarget)
        }}
      >
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        {board.agents && note && (
          <button
            className="icon-button card-ai-btn"
            aria-label="AI 解释与伴读"
            aria-expanded={aiMenuOpen}
            title="AI 解释、说明或教我理解这篇笔记"
            onPointerDown={() => {
              const sel = window.getSelection()
              const text =
                sel && sel.rangeCount > 0 && sheetRef.current?.contains(sel.anchorNode)
                  ? sel.toString().trim()
                  : ''
              setSelection(text)
            }}
            onClick={() => setAiMenuOpen((v) => !v)}
          >
            <Icon name="sparkles" />
          </button>
        )}
        <CardPin walk={walk} card={card} title={note?.title || path} />
        <button
          className="icon-button"
          aria-label="移到工作组"
          title="移动或复制到工作组"
          onClick={() => board.organize(path)}
        >
          <Icon name="groups" />
        </button>
        <button
          className="icon-button"
          disabled={!note}
          aria-label="查看局部关系"
          title="收起卡片，查看这篇笔记的局部关系"
          onClick={() => board.local(path)}
        >
          <Icon name="network" />
        </button>
        <button
          className="icon-button"
          aria-label="最小化到 Dock"
          title="最小化到 Dock"
          onClick={() => walk.minimize(path)}
        >
          <Icon name="minus" />
        </button>
        <button
          className="icon-button"
          aria-label={sizeLabel}
          title={sizeLabel + ' · 双击标题栏'}
          onClick={(e) => toggleSize(e.currentTarget)}
        >
          <Icon name={card.originalSize ? 'shrink' : 'expand'} />
        </button>
        <button
          className="icon-button close-card"
          aria-label="关闭卡片"
          title="关闭卡片"
          onClick={() => walk.close(path)}
        >
          <Icon name="close" />
        </button>
      </div>
      {aiMenuOpen && board.agents && note && (
        <div className="card-ai-menu" role="menu" aria-label="AI 伴读操作">
          <div className="card-ai-menu-head">
            <Icon name="sparkles" />
            <span>让 AI 围绕这篇笔记协助</span>
          </div>
          {noteAIPrompts(note.title || path, path, selection).map((item) => (
            <button
              key={item.id}
              type="button"
              role="menuitem"
              className="card-ai-option"
              onClick={() => {
                setAiMenuOpen(false)
                board.agents!.askAboutNote(
                  {path, x, y, w, h},
                  walk.visible,
                  walk.visible.map((c) => c.path),
                  item.prompt
                )
              }}
            >
              <strong>{item.label}</strong>
              <small>{item.desc}</small>
            </button>
          ))}
        </div>
      )}
      {note ? (
        <Content note={note} cards={cards} links={links} revision={revision} active={active} open={open} />
      ) : (
        <div className="missing-card">
          <p>当前索引中找不到这篇笔记。</p>
          <button className="text-button" onClick={board.search}>
            搜索笔记
          </button>
        </div>
      )}
      <div
        className="card-resize"
        aria-hidden="true"
        title="拖动调整大小"
        onPointerDown={(e) => down(e, true)}
        {...handle}
      >
        <Icon name="resize" />
      </div>
    </article>
  )
}

// An inactive group retains its readers, including each tab and scroll offset.
// Groups that have never been shown in this session do not load any notes.
const GroupSheets = memo(
  function GroupSheets({board, group}: {board: Board; group: Group}) {
    const current = group.id === board.walk.group.id
    const [visited, setVisited] = useState(current)
    if (!visited) {
      if (!current) return null
      setVisited(true)
    }
    return (
      <div hidden={!current}>
        {group.walk.items.map((card) => (
          <Sheet key={card.path} card={card} board={board} active={current && board.walk.active === card.path} />
        ))}
      </div>
    )
  },
  (prev, next) =>
    prev.group === next.group &&
    prev.board.walk.group.id !== prev.group.id &&
    next.board.walk.group.id !== next.group.id
)

export function WalkLayer({board, plane}: {board: Board; plane: RefObject<HTMLDivElement | null>}) {
  const {groups, visible, hops, active} = board.walk
  const byPath = new Map(visible.map((c) => [c.path, c]))
  // Two directions share the same curve, with an arrowhead at each end.
  const wires = useMemo(() => {
    const edges = new Map<string, {from: string; to: string; both: boolean}>()
    for (const {from, to} of hops) {
      const reverse = edges.get(JSON.stringify([to, from]))
      if (reverse) reverse.both = true
      else edges.set(JSON.stringify([from, to]), {from, to, both: false})
    }
    return Array.from(edges.values())
  }, [hops])
  return (
    <div ref={plane} className="walk-plane">
      <svg className="walk-wires" aria-hidden="true">
        <defs>
          <marker
            id="walk-arrow"
            viewBox="0 0 10 10"
            refX="10"
            refY="5"
            markerWidth="9"
            markerHeight="9"
            markerUnits="userSpaceOnUse"
            orient="auto-start-reverse"
          >
            <path fill="var(--accent)" d="M0 0L10 5L0 10L2 5Z" />
          </marker>
          <marker
            id="walk-pin"
            viewBox="0 0 10 10"
            refX="5"
            refY="5"
            markerWidth="8"
            markerHeight="8"
            markerUnits="userSpaceOnUse"
          >
            <circle cx="5" cy="5" r="4" fill="var(--accent)" />
          </marker>
        </defs>
        {wires.map(({from, to, both}) => {
          const a = byPath.get(from),
            b = byPath.get(to)
          if (!a || !b) return null
          return (
            <path
              className="walk-edge"
              data-active={active === to || active === from}
              key={JSON.stringify([from, to])}
              d={connector(a, b)}
              markerStart={both ? 'url(#walk-arrow)' : 'url(#walk-pin)'}
              markerEnd="url(#walk-arrow)"
            />
          )
        })}
        {board.agents?.cards.map((ac) => {
          if (ac.minimized || !ac.sourcePath) return null
          const src = byPath.get(ac.sourcePath)
          if (!src) return null
          return (
            <path
              className="walk-edge agent-wire"
              data-active={board.agents?.activeId === ac.id || active === ac.sourcePath}
              key={'agent-wire:' + ac.id}
              d={connector(src, ac)}
              markerStart="url(#walk-pin)"
              markerEnd="url(#walk-arrow)"
            />
          )
        })}
      </svg>
      {groups.map((group) => (
        <GroupSheets key={group.id} board={board} group={group} />
      ))}
      {board.agents?.cards.map((card) => (
        <AgentCard
          key={card.id}
          card={card}
          active={board.agents!.activeId === card.id}
          vaultRoot={board.walk.root}
          controller={board.agents!}
          cards={board.cards}
          activeNote={board.walk.active}
          openNotes={board.walk.visible.map((c) => c.path)}
          openNote={(path) => board.walk.open(path)}
          readingHeight={(viewport, width) => readingArea(viewport, width).height}
          openSettings={() => board.openSettings?.()}
        />
      ))}
    </div>
  )
}

export function WalkBar({board, showSearch}: {board: Board; showSearch: boolean}) {
  const {walk, search} = board
  const {visible, history, index} = walk
  return (
    <>
      {showSearch && (
        <button className="icon-button" onClick={search} title="搜索笔记" aria-label="搜索笔记">
          <Icon name="search" />
        </button>
      )}
      {history.length > 1 && (
        <div className="walk-history" role="group" aria-label="访问历史">
          <button
            className="icon-button"
            aria-label="上一个访问的笔记"
            title="后退  ⌥ ←"
            disabled={index <= 0}
            onClick={() => walk.step(-1)}
          >
            <Icon name="left" />
          </button>
          <button
            className="icon-button"
            aria-label="下一个访问的笔记"
            title="前进  ⌥ →"
            disabled={index >= history.length - 1}
            onClick={() => walk.step(1)}
          >
            <Icon name="right" />
          </button>
        </div>
      )}
      {visible.length > 0 && (
        <button
          className="dock-all"
          title={'将 ' + visible.length + ' 篇笔记收进 Dock'}
          aria-label="全部收起到 Dock"
          onClick={walk.minimizeAll}
        >
          <Icon name="dock" />
          <span>全部收起</span>
        </button>
      )}
    </>
  )
}

export function WalkDock({board}: {board: Board}) {
  const {walk, cards} = board
  const collapsed = walk.group.dockCollapsed
  const count = walk.docked.length
  const label = collapsed ? '展开 Dock' : '折叠 Dock'
  return (
    <div className="dock-space">
      <nav className="walk-dock" aria-label={'Dock，已收起 ' + count + ' 篇笔记'}>
        <button
          className="dock-toggle"
          title={label}
          aria-label={label}
          aria-expanded={!collapsed}
          onClick={() => walk.setDockCollapsed(!collapsed)}
        >
          <Icon name="layers" />
          <span>{count}</span>
          <Icon name="down" />
        </button>
        <div
          className="dock-items"
          hidden={collapsed}
          onWheel={(e) => {
            if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY
          }}
        >
          {walk.docked.map(({path, pinned}) => {
            const note = cards.get(path)
            const title = note?.title || path
            return (
              <div className="dock-item" key={path}>
                <button
                  className="dock-note"
                  title={(pinned ? '已固定 · ' : '') + '展开 · ' + path}
                  aria-label={'展开 ' + title}
                  onClick={() => walk.open(path)}
                >
                  <i style={{color: note ? nodeColor(note) : 'var(--muted)'}}>
                    <Icon name={pinned ? 'pin' : 'file'} />
                  </i>
                  <span>{title}</span>
                </button>
                <button
                  className="dock-close"
                  title="关闭卡片"
                  aria-label={'关闭 ' + title}
                  onClick={() => walk.close(path)}
                >
                  <Icon name="close" />
                </button>
              </div>
            )
          })}
        </div>
        {!collapsed && count > 1 && (
          <button
            className="dock-restore"
            aria-label="全部展开"
            title="全部展开并查看所有卡片"
            onClick={walk.restoreAll}
          >
            <Icon name="expand" />
            <span>全部展开</span>
          </button>
        )}
      </nav>
    </div>
  )
}
