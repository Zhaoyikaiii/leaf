import {tr} from './i18n.ts'
import {memo, useCallback, useMemo, useRef, useState, type PointerEvent, type RefObject} from 'react'
import {CardContent, type Connections} from './CardContent'
import {Icon} from './Icon'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {connector, noteSize, type Rect} from './boardGeometry'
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

// Only explicit framing reserves space for the overlay. Toggling the
// directory itself must not move the graph or the user's camera.
function libraryInset(plot: Element) {
  const library = plot.parentElement?.querySelector<HTMLElement>('.library:not([hidden])')
  return library && plot.clientWidth >= 800 ? library.offsetLeft + library.offsetWidth : 0
}

export function readingArea(plot: Element, cardWidth: number) {
  const {clientHeight: height, clientWidth: width} = plot
  const left = libraryInset(plot)
  const header = plot.parentElement!.getBoundingClientRect().top - plot.getBoundingClientRect().top
  const top = header + (width - left - cardWidth < 144 ? 72 : plot.parentElement?.querySelector('.scope-tools') ? 54 : 20)
  let bottom = height - 74
  for (const panel of plot.querySelectorAll<HTMLElement>('.dock-space,.minimap')) {
    if (panel.offsetHeight && panel.offsetLeft <= (width + left + cardWidth) / 2 + 10) bottom = Math.min(bottom, panel.offsetTop - 14)
  }
  const actions = plot.closest('.workspace-body')?.querySelector('.canvas-actions')?.getBoundingClientRect()
  const bounds = plot.getBoundingClientRect()
  if (actions && actions.right > bounds.left) bottom = Math.min(bottom, actions.top - bounds.top - 12)
  return {width: width - left, left, height: Math.max(80, bottom - top), bottom, top}
}

export function useCardDrag(cardRef: RefObject<HTMLElement | null>, rect: Rect, limits: {minW: number; maxW: number; minH: number; maxH: number}, onCommit: (next: Rect) => void, onLive?: (next: Rect | null) => void) {
  const drag = useRef<{x: number; y: number; scale: number; base: Rect; current: Rect; resize: boolean; moved: boolean} | null>(null)
  function down(e: PointerEvent<HTMLDivElement>, resize = false) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button,select,option,input')) return
    e.preventDefault()
    const el = cardRef.current, target = e.currentTarget
    target.setPointerCapture(e.pointerId)
    const scale = (el ? el.getBoundingClientRect().width / el.offsetWidth : target.getBoundingClientRect().width / target.offsetWidth) || 1
    const base = {x: Math.round(rect.x), y: Math.round(rect.y), w: Math.round(rect.w), h: Math.round(rect.h)}
    drag.current = {x: e.clientX, y: e.clientY, scale, base, current: base, resize, moved: false}
  }
  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    const d = drag.current, el = cardRef.current
    if (!d || !el || !e.currentTarget.hasPointerCapture(e.pointerId)) return
    const dx = (e.clientX - d.x) / d.scale, dy = (e.clientY - d.y) / d.scale, b = d.base
    const next: Rect = d.resize
      ? {x: b.x, y: b.y, w: Math.round(Math.max(limits.minW, Math.min(limits.maxW, b.w + dx))), h: Math.round(Math.max(limits.minH, Math.min(limits.maxH, b.h + dy)))}
      : {x: Math.round(b.x + dx), y: Math.round(b.y + dy), w: b.w, h: b.h}
    d.current = next; d.moved = true
    el.dataset.dragging = 'true'
    el.style.transform = `translate3d(${next.x}px,${next.y}px,0)`
    if (d.resize) { el.style.width = next.w + 'px'; el.style.height = next.h + 'px' }
    onLive?.(next)
  }
  function finish() {
    const d = drag.current, el = cardRef.current
    if (!d) return
    drag.current = null; onLive?.(null)
    if (el) {
      delete el.dataset.dragging
      el.style.transform = `translate(${d.current.x}px,${d.current.y}px)`
    }
    if (d.moved) onCommit(d.current)
  }
  const r = drag.current?.current ?? rect
  return {down, bind: {onPointerMove, onPointerUp: finish, onLostPointerCapture: finish}, style: {width: Math.round(r.w), height: Math.round(r.h), transform: `translate(${Math.round(r.x)}px,${Math.round(r.y)}px)`}}
}

const Content = memo(CardContent)

export function CardPin({walk, card, title}: {walk: Walk; card: Card; title: string}) {
  const label = card.pinned ? tr('取消固定') : tr('固定')
  return <button className="icon-button card-pin" aria-label={label + ' ' + title} aria-pressed={!!card.pinned} title={card.pinned ? label : tr('固定笔记，批量关闭时保留')} onClick={() => walk.togglePin(card.path)}><Icon name="pin" /></button>
}

function Sheet({board, card, active, onLive}: {board: Board; card: Card; active: boolean; onLive: (id: string, rect: Rect | null) => void}) {
  const {walk, links, revision, cards} = board, {path} = card, note = cards.get(path)
  const sheetRef = useRef<HTMLElement>(null)
  const open = useCallback((to: string) => walk.open(to, path), [walk.open, path])
  const frame = useCardDrag(sheetRef, card, noteSize, (next) => walk.change(path, next), (next) => onLive('note:' + path, next))

  const toggleSize = (el: HTMLElement) => {
    const vp = el.closest('.global-plot')!, width = Math.min(1120, Math.max(282, vp.clientWidth - libraryInset(vp) - 48))
    walk.toggleSize(path, width, Math.max(noteSize.minH, readingArea(vp, width).height))
  }
  const [visited, setVisited] = useState(!card.minimized)
  if (!visited) { if (card.minimized) return null; setVisited(true) }
  const sizeLabel = card.originalSize ? tr('还原大小') : tr('展开阅读')
  const selectCard = (target: EventTarget | null) => {
    if (!active && !(target as Element)?.closest('.card-handle button')) walk.activate(path)
  }

  return (
    <article ref={sheetRef} className="walk-card" aria-label={note?.title || path} data-active={active} data-expanded={!!card.originalSize} hidden={!!card.minimized}
      style={frame.style} onPointerDownCapture={(e) => selectCard(e.target)} onFocusCapture={(e) => selectCard(e.target)}>
      <button className="open-sheet" aria-label={tr('放大阅读')} onClick={() => walk.open(path)} />
      <div className="card-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind} onDoubleClick={(e) => { if (!(e.target as Element).closest('button')) toggleSize(e.currentTarget) }}>
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        <CardPin walk={walk} card={card} title={note?.title || path} />
        <button className="icon-button" aria-label={tr('移到工作组')} title={tr('移动或复制到工作组')} onClick={() => board.organize(path)}><Icon name="groups" /></button>
        <button className="icon-button" disabled={!note} aria-label={tr('查看局部关系')} title={tr('收起卡片，查看这篇笔记的局部关系')} onClick={() => board.local(path)}><Icon name="network" /></button>
        <button className="icon-button" aria-label={tr('最小化到 Dock')} title={tr('最小化到 Dock')} onClick={() => walk.minimize(path)}><Icon name="minus" /></button>
        <button className="icon-button" aria-label={sizeLabel} title={tr('{0} · 双击标题栏', sizeLabel)} onClick={(e) => toggleSize(e.currentTarget)}><Icon name={card.originalSize ? 'shrink' : 'expand'} /></button>
        <button className="icon-button close-card" aria-label={tr('关闭卡片')} title={tr('关闭卡片')} onClick={() => walk.close(path)}><Icon name="close" /></button>
      </div>
      {note ? <Content note={note} cards={cards} links={links} revision={revision} active={active} open={open} />
        : <div className="missing-card"><p>{tr('当前索引中找不到这篇笔记。')}</p><button className="text-button" onClick={board.search}>{tr('搜索笔记')}</button></div>}
      <div className="card-resize" aria-hidden="true" title={tr('拖动调整大小')} onPointerDown={(e) => frame.down(e, true)} {...frame.bind}><Icon name="resize" /></div>
    </article>
  )
}

const GroupSheets = memo(
  function GroupSheets({board, group, onLive}: {board: Board; group: Group; onLive: (id: string, rect: Rect | null) => void}) {
    const current = group.id === board.walk.group.id, [visited, setVisited] = useState(current)
    if (!visited) { if (!current) return null; setVisited(true) }
    return <div hidden={!current}>{group.walk.items.map((card) => <Sheet key={card.path} card={card} board={board} active={current && board.walk.active === card.path} onLive={onLive} />)}</div>
  },
  (prev, next) => prev.group === next.group && prev.board.walk.group.id !== prev.group.id && next.board.walk.group.id !== next.group.id
)

export function WalkLayer({board, plane, overview = false}: {board: Board; plane: RefObject<HTMLDivElement | null>; overview?: boolean}) {
  const {groups, visible, hops, active} = board.walk
  const byPath = useMemo(() => new Map(visible.map((c) => [c.path, c])), [visible])
  const liveTerminals = useMemo(() => new Map((board.agents?.herdr?.terminals || []).map((t) => [t.address, t])), [board.agents?.herdr?.terminals])
  const liveRects = useRef(new Map<string, Rect>()), wireEls = useRef(new Map<string, {el: SVGPathElement; aKey: string; bKey: string}>()), baseRects = useRef(new Map<string, Rect>())
  baseRects.current.clear()
  for (const c of visible) baseRects.current.set('note:' + c.path, c)
  const onLive = useCallback((key: string, rect: Rect | null) => {
    if (rect) liveRects.current.set(key, rect); else liveRects.current.delete(key)
    for (const w of wireEls.current.values()) {
      if (w.aKey !== key && w.bKey !== key) continue
      const a = liveRects.current.get(w.aKey) || baseRects.current.get(w.aKey), b = liveRects.current.get(w.bKey) || baseRects.current.get(w.bKey)
      if (a && b) w.el.setAttribute('d', connector(a, b, visible))
    }
  }, [visible])
  const bindWire = (wireKey: string, aKey: string, bKey: string) => (el: SVGPathElement | null) => {
    if (el) wireEls.current.set(wireKey, {el, aKey, bKey}); else wireEls.current.delete(wireKey)
  }
  const wires = useMemo(() => {
    const edges = new Map<string, {from: string; to: string; both: boolean}>()
    for (const {from, to} of hops) {
      const rev = edges.get(JSON.stringify([to, from]))
      if (rev) rev.both = true; else edges.set(JSON.stringify([from, to]), {from, to, both: false})
    }
    return Array.from(edges.values())
  }, [hops])

  return (
    <div ref={plane} className="walk-plane">
      <svg className="walk-wires" aria-hidden="true">
        <defs>
          <marker id="walk-arrow" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path fill="var(--accent)" d="M0 0L10 5L0 10L2 5Z" /></marker>
          <marker id="walk-pin" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="7" markerHeight="7" markerUnits="userSpaceOnUse"><circle cx="5" cy="5" r="3.6" fill="var(--accent)" /></marker>
        </defs>
        {wires.map(({from, to, both}) => {
          const a = byPath.get(from), b = byPath.get(to), k = JSON.stringify([from, to])
          return a && b ? <path ref={bindWire(k, 'note:' + from, 'note:' + to)} className="walk-edge" data-active={active === to || active === from} key={k} d={connector(a, b, visible)} markerStart={both ? 'url(#walk-arrow)' : 'url(#walk-pin)'} markerEnd="url(#walk-arrow)" /> : null
        })}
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
}

export function tileVisibleNotes(plot: Element, walk: Walk) {
  const area = readingArea(plot, plot.clientWidth)
  walk.tile(area.width - 32, area.height)
}

export function WalkBar({board}: {board: Board}) {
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
        <button className="icon-button tile-all" title={tr('平铺 {0} 张笔记卡片 ({1})', visible.length, tile)} aria-label={tr('平铺笔记卡片')} aria-keyshortcuts="Alt+T"
          onClick={(e) => tileVisibleNotes(e.currentTarget.closest('.global-plot')!, walk)}>
          <Icon name="layoutGrid" /><kbd>{tile}</kbd>
        </button>
      )}
      {visibleCount > 0 && <button className="icon-button dock-all" title={tr('将 {0} 张卡片收进 Dock', visibleCount)} aria-label={tr('全部收起到 Dock')}
        onClick={() => { walk.minimizeAll(); terminals?.minimizeAll() }}><Icon name="dock" /></button>}
    </div>
  )
}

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
