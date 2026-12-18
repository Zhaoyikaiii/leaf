import {tr} from './i18n.ts'
import {useLanguage} from './Language'
import {memo, useCallback, useLayoutEffect, useMemo, useRef, useState, type PointerEvent, type RefObject} from 'react'
import {CardContent, type Connections} from './CardContent'
import {Icon} from './Icon'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {connector, noteLimits, noteSize, type Rect} from './boardGeometry'
import {beginCardDrag, type CardLimits} from './cardDrag.ts'
import {libraryInset, readingArea, tilingArea} from './boardViewport'
import {shortcutKeys} from './shortcuts'
import type {Card, Group, Walk} from './useWalk'
import type {AgentController} from './useAgentCards'
import type {CanvasTerminalsController} from './useCanvasTerminals'
import {agentApi} from './api'
import {machineAccent} from './HerdrHub'
import {TerminalCanvasCard} from './TerminalCanvasCard'

export interface Board {
  walk: Walk; cards: Map<string, GlobalNode>; links: Connections; revision: number
  search: () => void; local: (path: string) => void; create: (point?: {x: number; y: number}) => void
  organize: (path: string) => void; agents?: AgentController; terminals?: CanvasTerminalsController
}

export function useCardDrag(cardRef: RefObject<HTMLElement | null>, rect: Rect, limits: CardLimits, onCommit: (next: Rect) => void, onLive?: (next: Rect | null) => void) {
  const drag = useRef<ReturnType<typeof beginCardDrag> | null>(null)
  useLayoutEffect(() => () => { drag.current?.cancel(); drag.current = null }, [])
  function down(e: PointerEvent<HTMLDivElement>, resize = false) {
    if (drag.current || e.button !== 0 || (e.target as HTMLElement).closest('button,select,option,input')) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = beginCardDrag(cardRef.current!, rect, limits, e, resize, onLive)
  }
  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    if (drag.current?.pointerId === e.pointerId) drag.current.move(e)
  }
  function finish(e: PointerEvent<HTMLDivElement>) {
    const d = drag.current
    if (d?.pointerId !== e.pointerId) return
    drag.current = null
    if (e.type !== 'pointerup') return d.cancel()
    d.move(e)
    const next = d.finish()
    if (next) onCommit(next)
  }
  const {x, y, w, h} = rect
  return {down, bind: {onPointerMove, onPointerUp: finish, onPointerCancel: finish, onLostPointerCapture: finish}, style: {width: Math.round(w), height: Math.round(h), transform: `translate(${Math.round(x)}px,${Math.round(y)}px)`}}
}

const Content = memo(CardContent)

export function CardPin({walk, card, title}: {walk: Pick<Walk, 'togglePin'>; card: Card; title: string}) {
  const label = card.pinned ? tr('取消固定') : tr('固定')
  return <button className="icon-button card-pin" aria-label={label + ' ' + title} aria-pressed={!!card.pinned} title={card.pinned ? label : tr('固定笔记，批量关闭时保留')} onClick={() => walk.togglePin(card.path)}><Icon name="pin" /></button>
}

type SheetProps = Pick<Board, 'links' | 'revision' | 'cards' | 'organize' | 'local' | 'search'> & {
  walk: Walk['commands']; card: Card; active: boolean; onLive: (path: string, rect: Rect | null) => void
}

const Sheet = memo(function Sheet({walk, links, revision, cards, organize, local, search, card, active, onLive}: SheetProps) {
  useLanguage()
  const {path} = card, note = cards.get(path)
  const sheetRef = useRef<HTMLElement>(null)
  const open = useCallback((to: string) => walk.open(to, path), [walk.open, path])
  const frame = useCardDrag(sheetRef, card, noteLimits(card.w, card.h), (next) => walk.change(path, next), (next) => onLive(path, next))

  const toggleSize = (el: HTMLElement) => {
    const vp = el.closest('.global-plot')!, width = Math.min(1120, Math.max(282, vp.clientWidth - libraryInset(vp) - 48))
    walk.toggleSize(path, width, Math.max(noteSize.minH, readingArea(vp, width).height))
  }
  const [visited, setVisited] = useState(!card.minimized)
  if (!visited) { if (card.minimized) return null; setVisited(true) }
  const sizeLabel = card.originalSize ? tr('还原大小') : tr('展开阅读')
  const lockLabel = card.lockedSize && tr('已锁定平铺尺寸（{0}×{1}），点击取消锁定', card.w, card.h)
  const selectCard = (target: EventTarget | null) => {
    if (!active && !(target as Element)?.closest('.card-handle button')) walk.activate(path)
  }

  return (
    <article ref={sheetRef} className="walk-card" aria-label={note?.title || path} data-active={active} data-expanded={!!card.originalSize} hidden={!!card.minimized}
      style={frame.style} onPointerDownCapture={(e) => selectCard(e.target)} onFocusCapture={(e) => selectCard(e.target)}>
      <button className="open-sheet" aria-label={tr('放大阅读')} onClick={() => walk.locate(path)} />
      <div className="card-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind} onDoubleClick={(e) => { if (!(e.target as Element).closest('button')) toggleSize(e.currentTarget) }}>
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        {lockLabel && <button className="icon-button card-size-lock" aria-pressed="true" aria-label={lockLabel} title={lockLabel}
          onClick={() => walk.toggleSizeLock(path)}><Icon name="lock" /></button>}
        <CardPin walk={walk} card={card} title={note?.title || path} />
        <button className="icon-button" aria-label={tr('移到工作组')} title={tr('移动或复制到工作组')} onClick={() => organize(path)}><Icon name="groups" /></button>
        <button className="icon-button" disabled={!note} aria-label={tr('查看局部关系')} title={tr('收起卡片，查看这篇笔记的局部关系')} onClick={() => local(path)}><Icon name="network" /></button>
        <button className="icon-button" aria-label={tr('最小化到 Dock')} title={tr('最小化到 Dock')} onClick={() => walk.minimize(path)}><Icon name="minus" /></button>
        <button className="icon-button" aria-label={sizeLabel} title={tr('{0} · 双击标题栏', sizeLabel)} onClick={(e) => toggleSize(e.currentTarget)}><Icon name={card.originalSize ? 'shrink' : 'expand'} /></button>
        <button className="icon-button close-card" aria-label={tr('关闭卡片')} title={tr('关闭卡片')} onClick={() => walk.close(path)}><Icon name="close" /></button>
      </div>
      {note ? <Content note={note} cards={cards} links={links} revision={revision} active={active} open={open} />
        : <div className="missing-card"><p>{tr('当前索引中找不到这篇笔记。')}</p><button className="text-button" onClick={() => search()}>{tr('搜索笔记')}</button></div>}
      <div className="card-resize" aria-hidden="true" title={tr('拖动调整大小')} onPointerDown={(e) => frame.down(e, true)} {...frame.bind}><Icon name="resize" /></div>
    </article>
  )
})

const GroupSheets = memo(
  function GroupSheets({board, group, onLive}: {board: Board; group: Group; onLive: (id: string, rect: Rect | null) => void}) {
    const current = group.id === board.walk.group.id, [visited, setVisited] = useState(current)
    if (!visited) { if (!current) return null; setVisited(true) }
    const {walk, cards, links, revision, organize, local, search} = board
    return <div hidden={!current}>{group.walk.items.map((card) => (
      <Sheet key={card.path} card={card} active={current && walk.active === card.path} onLive={onLive}
        walk={walk.commands} cards={cards} links={links} revision={revision} organize={organize} local={local} search={search} />
    ))}</div>
  },
  (prev, next) => prev.board === next.board || (prev.group === next.group && prev.board.walk.group.id !== prev.group.id && next.board.walk.group.id !== next.group.id)
)

export const WalkLayer = memo(function WalkLayer({board, plane, overview = false}: {board: Board; plane: RefObject<HTMLDivElement | null>; overview?: boolean}) {
  const {groups, visible, hops, active} = board.walk
  const visibleRef = useRef(visible)
  const liveTerminals = useMemo(() => new Map((board.agents?.herdr?.terminals || []).map((t) => [t.address, t])), [board.agents?.herdr?.terminals])
  const liveRects = useRef(new Map<string, Rect>()), wireEls = useRef(new Map<SVGPathElement, {from: string; to: string}>())
  const route = useCallback(() => {
    if (!wireEls.current.size) return
    // 非端点的卡片也会改变平铺列之间的走线路径。
    const rects = new Map(visibleRef.current.map(c => [c.path, liveRects.current.get(c.path) ?? c]))
    const obstacles = [...rects.values()]
    for (const [el, {from, to}] of wireEls.current) {
      const d = connector(rects.get(from)!, rects.get(to)!, obstacles)
      if (el.getAttribute('d') !== d) el.setAttribute('d', d)
    }
  }, [])
  const onLive = useCallback((path: string, rect: Rect | null) => {
    if (rect) liveRects.current.set(path, rect); else liveRects.current.delete(path)
    route()
  }, [route])
  const wires = useMemo(() => {
    const paths = new Set(visible.map(c => c.path))
    const edges = new Map<string, {from: string; to: string; both: boolean}>()
    for (const {from, to} of hops) {
      if (!paths.has(from) || !paths.has(to)) continue
      const rev = edges.get(JSON.stringify([to, from]))
      if (rev) rev.both = true; else edges.set(JSON.stringify([from, to]), {from, to, both: false})
    }
    return Array.from(edges, ([key, edge]) => ({...edge, key, bind(el: SVGPathElement | null) {
      if (!el) return
      wireEls.current.set(el, edge)
      return () => { wireEls.current.delete(el) }
    }}))
  }, [hops, visible])
  useLayoutEffect(() => { visibleRef.current = visible; route() }, [visible, wires, route])

  return (
    <div ref={plane} className="walk-plane">
      <svg className="walk-wires" aria-hidden="true">
        <defs>
          <marker id="walk-arrow" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path fill="var(--accent)" d="M0 0L10 5L0 10L2 5Z" /></marker>
          <marker id="walk-pin" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="7" markerHeight="7" markerUnits="userSpaceOnUse"><circle cx="5" cy="5" r="3.6" fill="var(--accent)" /></marker>
        </defs>
        {wires.map(({key, from, to, both, bind}) => (
          <path key={key} ref={bind} className="walk-edge" data-active={active === to || active === from} markerStart={both ? 'url(#walk-arrow)' : 'url(#walk-pin)'} markerEnd="url(#walk-arrow)" />
        ))}
      </svg>
      {groups.map((group) => <GroupSheets key={group.id} board={board} group={group} onLive={onLive} />)}
      {board.terminals && Object.entries(board.terminals.groups).map(([gid, cards]) => {
        const isCurrent = gid === board.terminals!.currentGroupId
        return (
          <div key={gid} hidden={!isCurrent}>
            {cards.map((card) => {
              const live = liveTerminals.get(card.terminal)
              return (
                <TerminalCanvasCard
                  key={card.id}
                  card={card}
                  liveTerm={live}
                  active={isCurrent && board.terminals!.activeId === card.id}
                  overview={overview}
                  onMove={(rect) => board.terminals!.move(card.id, rect)}
                  onActivate={() => board.terminals!.activate(card.id)}
                  onMinimize={() => board.terminals!.minimize(card.id)}
                  onRemove={() => board.terminals!.remove(card.id)}
                  onOpenPanel={() => {
                    if (board.agents) {
                      void board.agents.openTerminalInPanel(live || {address: card.terminal, machine: card.machine, title: card.title, program: card.program, cwd: card.cwd})
                    }
                  }}
                  onMoveToPanel={() => {
                    if (board.agents) {
                      void board.agents.openTerminalInPanel(live || {address: card.terminal, machine: card.machine, title: card.title, program: card.program, cwd: card.cwd})
                    }
                    board.terminals!.remove(card.id)
                  }}
                  onOpenHerdr={board.agents?.herdr?.app_available === false ? undefined : () => {
                    void agentApi.focusHerdr(card.terminal, 'focus').catch(() => {})
                  }}
                  onReconnect={() => {
                    void board.terminals!.place(live || {address: card.terminal, machine: card.machine, title: card.title, program: card.program, cwd: card.cwd})
                  }}
                />
              )
            })}
          </div>
        )
      })}
    </div>
  )
})

export function tileVisibleNotes(plot: Element, walk: Walk) {
  const area = tilingArea(plot)
  walk.tile(area.width, area.height)
}

export const WalkBar = memo(function WalkBar({board}: {board: Board}) {
  const {walk, terminals} = board, {visible, history, index} = walk
  const visibleCount = visible.length + (terminals?.visible.length || 0)
  if (!visibleCount && history.length < 2) return null
  const {tile, back, forward} = shortcutKeys()
  return (
    <div className="walk-controls">
      {history.length > 1 && (
        <div className="walk-history" role="group" aria-label={tr('访问历史')}>
          <button className="icon-button" aria-label={tr('上一个访问的笔记')} title={tr('后退  {0}', back)} disabled={index <= 0} onClick={() => walk.step(-1)}><Icon name="left" /></button>
          <button className="icon-button" aria-label={tr('下一个访问的笔记')} title={tr('前进  {0}', forward)} disabled={index >= history.length - 1} onClick={() => walk.step(1)}><Icon name="right" /></button>
        </div>
      )}
      {visible.length > 1 && (
        <button className="icon-button tile-all" aria-label={tr('平铺笔记卡片')} aria-keyshortcuts="Alt+T"
          aria-description={tr('平铺 {0} 张笔记卡片 ({1})', visible.length, tile)}
          onClick={(e) => tileVisibleNotes(e.currentTarget.closest('.global-plot')!, walk)}>
          <Icon name="layoutGrid" />
        </button>
      )}
      {visibleCount > 0 && <button className="icon-button dock-all" title={tr('将 {0} 张卡片收进 Dock', visibleCount)} aria-label={tr('全部收起到 Dock')}
        onClick={() => { walk.minimizeAll(); terminals?.minimizeAll() }}><Icon name="dock" /></button>}
    </div>
  )
})

export function WalkDock({board}: {board: Board}) {
  const {walk, cards, terminals} = board, collapsed = walk.group.dockCollapsed
  const dockedTerminals = terminals?.docked || []
  const count = walk.docked.length + dockedTerminals.length, label = collapsed ? tr('展开 Dock') : tr('折叠 Dock')
  return (
    <div className="dock-space">
      <nav className="walk-dock" aria-label={tr('Dock，已收起 {0} 张卡片', count)}>
        <button className="dock-toggle" title={label} aria-label={label} aria-expanded={!collapsed} onClick={() => walk.setDockCollapsed(!collapsed)}><Icon name="layers" /><span>{count}</span><Icon name="down" /></button>
        <div className="dock-items" hidden={collapsed} onWheel={(e) => { if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY }}>
          {walk.docked.map(({path, pinned}) => {
            const note = cards.get(path), title = note?.title || path
            return (
              <div className="dock-item" key={path}>
                <button className="dock-note" title={tr('{0}展开 · {1}', (pinned ? tr('已固定 · ') : ''), path)} aria-label={tr('展开 {0}', title)} onClick={() => walk.open(path)}>
                  <i style={{color: note ? nodeColor(note) : 'var(--muted)'}}><Icon name={pinned ? 'pin' : 'file'} /></i><span>{title}</span>
                </button>
                <button className="dock-close" title={tr('关闭卡片')} aria-label={tr('关闭 {0}', title)} onClick={() => walk.close(path)}><Icon name="close" /></button>
              </div>
            )
          })}
          {dockedTerminals.map((card) => {
            const title = card.title || card.terminal
            const color = machineAccent(card.machine, !card.machine)
            return (
              <div className="dock-item" key={card.id}>
                <button className="dock-note" title={tr('展开终端 · {0} · {1}', card.machine || tr('本机'), card.terminal)} aria-label={tr('展开终端 {0}', title)}
                  onClick={() => terminals!.restore(card.id)}>
                  <i style={{color}}><Icon name="terminal" /></i><span>{card.machine ? `${card.machine} · ` : ''}{title}</span>
                </button>
                <button className="dock-close" title={tr('移出画布（保留后台终端）')} aria-label={tr('移出终端 {0}', title)} onClick={() => terminals!.remove(card.id)}><Icon name="close" /></button>
              </div>
            )
          })}
        </div>
        {!collapsed && count > 1 && <button className="dock-restore" aria-label={tr('全部展开')} title={tr('全部展开并查看所有卡片')}
          onClick={() => { walk.restoreAll(); terminals?.restoreAll() }}><Icon name="expand" /><span>{tr('全部展开')}</span></button>}
      </nav>
    </div>
  )
}
