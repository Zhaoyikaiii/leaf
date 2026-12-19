import {tr} from './i18n.ts'
import {useLanguage} from './Language'
import {memo, useCallback, useId, useLayoutEffect, useMemo, useRef, useState, type PointerEvent, type RefObject} from 'react'
import {CardContent, type Connections} from './CardContent'
import {Icon} from './Icon'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {bounds, connector, noteLimits, type Rect} from './boardGeometry'
import {beginCardDrag, type CardLimits} from './cardDrag.ts'
import {tilingArea} from './boardViewport'
import {formatCombo, resolveShortcut, toAriaKeyShortcuts, withShortcutHint} from './commands'
import {useView} from './store'
import type {Card, Group, Walk} from './useWalk'
import {canvasLayout, tileCards} from './walkState'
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
  // 展开时与 planeTransform 反向取整，避免奇数宽高下两个半像素叠成 1px 偏移。
  const dpr = 'originalSize' in rect && rect.originalSize ? window.devicePixelRatio : 0
  const snap = (v: number) => dpr ? -Math.round(-v * dpr) / dpr : Math.round(v)
  return {down, bind: {onPointerMove, onPointerUp: finish, onPointerCancel: finish, onLostPointerCapture: finish}, style: {width: Math.round(w), height: Math.round(h), transform: `translate(${snap(x)}px,${snap(y)}px)`}}
}

export function CardPin({walk, card, title}: {walk: Pick<Walk, 'togglePin'>; card: Card; title: string}) {
  const label = card.pinned ? tr('取消固定') : tr('固定')
  return <button className="icon-button card-pin" aria-label={label + ' ' + title} aria-pressed={!!card.pinned} title={card.pinned ? label : tr('固定笔记，批量关闭时保留')} onClick={() => walk.togglePin(card.path)}><Icon name="pin" /></button>
}

type SheetProps = Pick<Board, 'links' | 'revision' | 'cards' | 'organize' | 'local' | 'search'> & {
  walk: Walk['commands']; card: Card; tabs: Card[]; canMerge: boolean; active: boolean; onLive: (path: string, rect: Rect | null) => void; onFocusNote?: () => void
}

type TabStripProps = Pick<SheetProps, 'walk' | 'cards' | 'search' | 'card' | 'tabs' | 'canMerge'> & {id: string}

function TabStrip({walk, cards, search, card, tabs, canMerge, id}: TabStripProps) {
  const list = useRef<HTMLDivElement>(null)
  const add = card.tabHost ? tr('搜索并打开新标签页') : tr('设为标签阅读区并搜索笔记')
  useLayoutEffect(() => {
    const strip = list.current!, selected = strip.querySelector<HTMLElement>('[aria-selected=true]')!.parentElement!
    // Scroll only the strip. Scrolling canvas ancestors would offset the camera.
    const reveal = () => {
      const left = selected.offsetLeft, right = left + selected.offsetWidth
      if (left < strip.scrollLeft) strip.scrollLeft = left
      else if (right > strip.scrollLeft + strip.clientWidth) strip.scrollLeft = right - strip.clientWidth
    }
    reveal()
    const observer = new ResizeObserver(reveal)
    observer.observe(strip)
    return () => observer.disconnect()
  }, [card.path, tabs.length])

  return (
    <div className="card-tab-strip">
      <div className="card-tabs" ref={list} role="tablist" aria-label={tr('笔记标签页')}
        onWheel={e => { if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY }}>
        {tabs.map(({path}, i) => {
          const note = cards.get(path), title = note?.title || path, selected = path === card.path
          const detach = tr('将「{0}」分离为独立卡片', title), close = tr('关闭标签页「{0}」', title)
          return (
            <div className="card-tab" key={path} role="presentation" data-selected={selected}
              onAuxClick={e => { if (e.button === 1) { e.preventDefault(); walk.close(path) } }}>
              <button role="tab" id={id + '-tab-' + i} aria-controls={id + '-panel-' + i} aria-selected={selected}
                tabIndex={selected ? 0 : -1} title={title} onClick={() => walk.switchTab(path)}
                onKeyDown={e => {
                  if (e.altKey || e.metaKey || e.ctrlKey || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
                  e.preventDefault()
                  const next = e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : (i + (e.key === 'ArrowLeft' ? -1 : 1) + tabs.length) % tabs.length
                  document.getElementById(id + '-tab-' + next)?.focus({preventScroll: true})
                  walk.switchTab(tabs[next].path)
                }}>
                <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} /><span>{title}</span>
              </button>
              {tabs.length > 1 && <button className="icon-button" aria-label={detach} title={detach} tabIndex={selected ? 0 : -1}
                onClick={() => walk.detachTab(path)}><Icon name="detach" /></button>}
              <button className="icon-button close-tab" aria-label={close} title={close} tabIndex={selected ? 0 : -1}
                onClick={() => walk.close(path)}><Icon name="close" /></button>
            </div>
          )
        })}
      </div>
      {canMerge && <button className="icon-button" title={tr('收拢其他卡片')} aria-label={tr('收拢其他卡片')}
        onClick={() => walk.mergeUnpinnedIntoTabs(card.path)}><Icon name="layers" /></button>}
      <button className="icon-button" title={add} aria-label={add}
        onClick={() => { if (!card.tabHost) walk.toggleTabHost(card.path); search() }}><Icon name="plus" /></button>
    </div>
  )
}

type TabBodyProps = Pick<SheetProps, 'walk' | 'links' | 'revision' | 'cards' | 'search' | 'active'> & {
  path: string; selected: boolean; id?: string; index: number
}

// Keep visited editors and scroll positions alive while their tab is hidden.
const TabBody = memo(function TabBody({walk, links, revision, cards, search, active, path, selected, id, index}: TabBodyProps) {
  useLanguage()
  const [visited, setVisited] = useState(selected)
  if (selected && !visited) setVisited(true)
  const note = cards.get(path)
  const open = useCallback((to: string) => walk.open(to, path), [walk.open, path])
  return (
    <div className="card-tab-body" hidden={!selected} role={id ? 'tabpanel' : undefined}
      id={id && id + '-panel-' + index} aria-labelledby={id && id + '-tab-' + index}>
      {(selected || visited) && (note ? <CardContent note={note} cards={cards} links={links} revision={revision} active={active} open={open} />
        : <div className="missing-card"><p>{tr('当前索引中找不到这篇笔记。')}</p><button className="text-button" onClick={() => search()}>{tr('搜索笔记')}</button></div>)}
    </div>
  )
})

const Sheet = memo(function Sheet({walk, links, revision, cards, organize, local, search, card, tabs, canMerge, active, onLive, onFocusNote}: SheetProps) {
  useLanguage()
  const {path} = card, note = cards.get(path)
  const sheetRef = useRef<HTMLElement>(null)
  const id = useId(), tabbed = tabs.length > 1 || card.tabHost
  const frame = useCardDrag(sheetRef, card, noteLimits(card.w, card.h), (next) => walk.change(path, next), (next) => onLive(path, next))

  const toggleSize = (el: HTMLElement) => {
    const area = tilingArea(el.closest('.global-plot')!)
    walk.toggleSize(path, area.width, area.height)
  }
  const [visited, setVisited] = useState(!card.minimized)
  if (!visited) { if (card.minimized) return null; setVisited(true) }
  const sizeLabel = card.originalSize ? tr('还原大小') : tr('展开阅读')
  const hostLabel = card.tabHost ? tr('取消标签阅读区') : tr('设为标签阅读区')
  const lockLabel = card.lockedSize && tr('已锁定平铺尺寸（{0}×{1}），点击取消锁定', card.w, card.h)
  const selectCard = (target: EventTarget | null) => {
    onFocusNote?.()
    if (!active && !(target as Element)?.closest('.card-handle button,.card-tab-strip')) walk.activate(path)
  }

  return (
    <article ref={sheetRef} className="walk-card" data-note-path={path} aria-label={note?.title || path} data-active={active} data-expanded={!!card.originalSize} hidden={!!card.minimized}
      style={frame.style} onPointerDownCapture={(e) => selectCard(e.target)} onFocusCapture={(e) => selectCard(e.target)}>
      <button className="open-sheet" aria-label={tr('放大阅读')} onClick={() => walk.locate(path)} />
      <div className="card-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind} onDoubleClick={(e) => { if (!(e.target as Element).closest('button')) toggleSize(e.currentTarget) }}>
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        {lockLabel && <button className="icon-button card-size-lock" aria-pressed="true" aria-label={lockLabel} title={lockLabel}
          onClick={() => walk.toggleSizeLock(path)}><Icon name="lock" /></button>}
        <button className="icon-button tab-host" aria-label={hostLabel} title={hostLabel} aria-pressed={!!card.tabHost}
          onClick={() => walk.toggleTabHost(path)}><Icon name="tabs" /></button>
        <CardPin walk={walk} card={card} title={note?.title || path} />
        <button className="icon-button" aria-label={tr('移到工作组')} title={tr('移动或复制到工作组')} onClick={() => organize(path)}><Icon name="groups" /></button>
        <button className="icon-button" disabled={!note} aria-label={tr('查看局部关系')} title={tr('收起卡片，查看这篇笔记的局部关系')} onClick={() => local(path)}><Icon name="network" /></button>
        <button className="icon-button" aria-label={tr('最小化到 Dock')} title={tr('最小化到 Dock')} onClick={() => walk.minimize(path)}><Icon name="minus" /></button>
        <button className="icon-button" aria-label={sizeLabel} title={tr('{0} · 双击标题栏', sizeLabel)} onClick={(e) => toggleSize(e.currentTarget)}><Icon name={card.originalSize ? 'shrink' : 'expand'} /></button>
        <button className="icon-button close-card" aria-label={tr('关闭卡片')} title={tr('关闭卡片')} onClick={() => walk.close(path)}><Icon name="close" /></button>
      </div>
      {tabbed && <TabStrip id={id} walk={walk} cards={cards} search={search} card={card} tabs={tabs} canMerge={canMerge} />}
      {tabs.map((tab, i) => <TabBody key={tab.path} id={tabbed ? id : undefined} index={i} path={tab.path}
        selected={tab.path === path} active={active && tab.path === path} walk={walk} cards={cards} links={links} revision={revision} search={search} />)}
      <div className="card-resize" aria-hidden="true" title={tr('拖动调整大小')} onPointerDown={(e) => frame.down(e, true)} {...frame.bind}><Icon name="resize" /></div>
    </article>
  )
})

const GroupSheets = memo(
  function GroupSheets({board, group, onLive}: {board: Board; group: Group; onLive: (id: string, rect: Rect | null) => void}) {
    const current = group.id === board.walk.group.id, [visited, setVisited] = useState(current)
    if (!visited) { if (!current) return null; setVisited(true) }
    const {walk, cards, links, revision, organize, local, search, terminals} = board
    const sheets = current ? walk.sheets : canvasLayout(group.walk).sheets
    const unpinned = group.walk.items.filter(c => !c.minimized && !c.pinned).length
    return <div hidden={!current}>{sheets.map(({key, card, tabs}) => (
      <Sheet key={key} card={card} tabs={tabs} active={current && walk.active === card.path} onLive={onLive}
        onFocusNote={terminals?.deactivate}
        canMerge={unpinned > tabs.filter(c => !c.pinned).length}
        walk={walk.commands} cards={cards} links={links} revision={revision} organize={organize} local={local} search={search} />
    ))}</div>
  },
  (prev, next) => prev.board === next.board || (prev.group === next.group && prev.board.walk.group.id !== prev.group.id && next.board.walk.group.id !== next.group.id)
)

export const WalkLayer = memo(function WalkLayer({board, plane, overview = false, onCardInteract}: {
  board: Board; plane: RefObject<HTMLDivElement | null>; overview?: boolean; onCardInteract?: (active: boolean) => void
}) {
  const {groups, visible, canvasHops, active} = board.walk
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
    const wasActive = liveRects.current.size > 0
    if (rect) liveRects.current.set(path, rect); else liveRects.current.delete(path)
    const isActive = liveRects.current.size > 0
    if (isActive !== wasActive || isActive) onCardInteract?.(isActive)
    route()
  }, [route, onCardInteract])
  const wires = useMemo(() => {
    const edges = new Map<string, {from: string; to: string; both: boolean}>()
    for (const {from, to} of canvasHops) {
      const rev = edges.get(JSON.stringify([to, from]))
      if (rev) rev.both = true; else edges.set(JSON.stringify([from, to]), {from, to, both: false})
    }
    return Array.from(edges, ([key, edge]) => ({...edge, key, bind(el: SVGPathElement | null) {
      if (!el) return
      wireEls.current.set(el, edge)
      return () => { wireEls.current.delete(el) }
    }}))
  }, [canvasHops])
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
                  onToggleFullscreen={() => {
                    const plot = plane.current?.closest('.global-plot')
                    if (!plot) return
                    board.terminals!.toggleFullscreen(card.id, tilingArea(plot), board.walk.viewportCenter.current)
                  }}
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

export function computeTerminalTileRects(
  area: {width: number; height: number},
  noteBounds: Rect,
  termCount: number,
): Rect[] {
  if (termCount <= 0) return []
  const GAP = 14
  const x = Math.round(noteBounds.x + noteBounds.w + GAP)
  const y = Math.round(noteBounds.y)
  const w = Math.max(320, Math.round(area.width - noteBounds.w - GAP))
  const totalH = Math.max(240, Math.round(area.height))
  const rowH = Math.max(200, Math.floor((totalH - GAP * (termCount - 1)) / termCount))
  return Array.from({length: termCount}, (_, i) => ({
    x,
    y: y + i * (rowH + GAP),
    w,
    h: i === termCount - 1 ? totalH - i * (rowH + GAP) : rowH,
  }))
}

export function tileVisibleNotes(plot: Element, walk: Walk, terminals?: CanvasTerminalsController) {
  const area = tilingArea(plot)
  const visTerms = terminals?.visible || []
  if (visTerms.length > 0 && walk.visible.length > 0 && area.width >= 760) {
    const GAP = 14
    const termW = Math.min(540, Math.max(360, Math.round(area.width * 0.34)))
    const noteW = Math.max(360, area.width - termW - GAP)
    const preview = tileCards(walk, noteW, area.height)
    const tiledNotes = preview.items.filter(c => !c.minimized)
    const noteBounds = tiledNotes.length
      ? bounds(tiledNotes)
      : {x: Math.round(-noteW / 2), y: Math.round(-area.height / 2), w: noteW, h: area.height}
    walk.tile(noteW, area.height)
    const termRects = computeTerminalTileRects(area, noteBounds, visTerms.length)
    visTerms.forEach((t, i) => {
      if (termRects[i]) terminals!.move(t.id, termRects[i])
    })
    return
  }
  walk.tile(area.width, area.height)
}

export function resizeFocusedNote(plot: Element, walk: Walk, path: string, delta: 1 | -1) {
  const area = tilingArea(plot)
  walk.resizeFocused(path, area.width, area.height, delta)
}

export function toggleFullscreenNote(plot: Element, walk: Walk, path: string) {
  const area = tilingArea(plot)
  walk.toggleSize(path, area.width, area.height)
}

export function toggleFullscreenTerminal(plot: Element, walk: Walk, terminals: CanvasTerminalsController, id: string) {
  const area = tilingArea(plot)
  terminals.toggleFullscreen(id, area, walk.viewportCenter.current)
}

export const WalkBar = memo(function WalkBar({board}: {board: Board}) {
  const leaderKey = useView(s => s.leaderKey)
  const keybindings = useView(s => s.keybindings)
  const {walk, terminals} = board, {visible, history, index} = walk
  const tileCount = canvasLayout(walk).sheets.length
  const visibleCount = visible.length + (terminals?.visible.length || 0)
  if (!visibleCount && history.length < 2) return null
  const tileCombo = resolveShortcut('canvas.tile', keybindings)
  const backCombo = resolveShortcut('canvas.back', keybindings)
  const forwardCombo = resolveShortcut('canvas.forward', keybindings)
  const dockCombo = resolveShortcut('canvas.dockAll', keybindings)
  const tileText = formatCombo(tileCombo, leaderKey)
  return (
    <div className="walk-controls">
      {history.length > 1 && (
        <div className="walk-history" role="group" aria-label={tr('访问历史')}>
          <button className="icon-button" aria-label={tr('上一个访问的笔记')} aria-keyshortcuts={toAriaKeyShortcuts(backCombo, leaderKey)} title={withShortcutHint(tr('后退'), backCombo, leaderKey)} disabled={index <= 0} onClick={() => walk.step(-1)}><Icon name="left" /></button>
          <button className="icon-button" aria-label={tr('下一个访问的笔记')} aria-keyshortcuts={toAriaKeyShortcuts(forwardCombo, leaderKey)} title={withShortcutHint(tr('前进'), forwardCombo, leaderKey)} disabled={index >= history.length - 1} onClick={() => walk.step(1)}><Icon name="right" /></button>
        </div>
      )}
      {tileCount > 0 && (
        <button className="icon-button tile-all" aria-label={tr('平铺笔记卡片')} aria-keyshortcuts={toAriaKeyShortcuts(tileCombo, leaderKey)}
          title={tileText ? tr('平铺 {0} 张笔记卡片 ({1})', tileCount, tileText) : tr('平铺笔记卡片')}
          aria-description={tileText ? tr('平铺 {0} 张笔记卡片 ({1})', tileCount, tileText) : tr('平铺笔记卡片')}
          onClick={(e) => tileVisibleNotes(e.currentTarget.closest('.global-plot')!, walk, terminals)}>
          <Icon name="layoutGrid" />
        </button>
      )}
      {visibleCount > 0 && <button className="icon-button dock-all" aria-keyshortcuts={toAriaKeyShortcuts(dockCombo, leaderKey)} title={withShortcutHint(tr('将 {0} 张卡片收进 Dock', visibleCount), dockCombo, leaderKey)} aria-label={tr('全部收起到 Dock')}
        onClick={() => { walk.minimizeAll(); terminals?.minimizeAll() }}><Icon name="dock" /></button>}
    </div>
  )
})

export function WalkDock({board}: {board: Board}) {
  const {walk, cards, terminals} = board, collapsed = walk.group.dockCollapsed
  const leaderKey = useView(s => s.leaderKey)
  const keybindings = useView(s => s.keybindings)
  const restoreCombo = resolveShortcut('canvas.restoreAll', keybindings)
  const dockedTerminals = terminals?.docked || []
  const count = walk.docked.length + dockedTerminals.length, label = collapsed ? tr('展开 Dock') : tr('折叠 Dock')
  return (
    <nav className="walk-dock" aria-label={tr('Dock，已收起 {0} 张卡片', count)}>
      <button className="dock-toggle" title={label} aria-label={label} aria-expanded={!collapsed} onClick={() => walk.setDockCollapsed(!collapsed)}><Icon name="layers" /><span>{count}</span><Icon name="down" /></button>
      <div className="dock-items" hidden={collapsed} onWheel={(e) => { if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY }}>
        {walk.docked.map(({path, pinned}) => {
          const note = cards.get(path), title = note?.title || path
          return (
            <div className="dock-item" key={path}>
              <button className="dock-note" data-dock-path={path} title={tr('{0}展开 · {1}', (pinned ? tr('已固定 · ') : ''), path)} aria-label={tr('展开 {0}', title)} onClick={() => walk.open(path)}>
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
              <button className="dock-note" data-dock-terminal={card.id} title={tr('展开终端 · {0} · {1}', card.machine || tr('本机'), card.terminal)} aria-label={tr('展开终端 {0}', title)}
                onClick={() => terminals!.restore(card.id)}>
                <i style={{color}}><Icon name="terminal" /></i><span>{card.machine ? `${card.machine} · ` : ''}{title}</span>
              </button>
              <button className="dock-close" title={tr('移出画布（保留后台终端）')} aria-label={tr('移出终端 {0}', title)} onClick={() => terminals!.remove(card.id)}><Icon name="close" /></button>
            </div>
          )
        })}
      </div>
      {!collapsed && count > 1 && <button className="dock-restore" aria-label={tr('全部展开')} aria-keyshortcuts={toAriaKeyShortcuts(restoreCombo, leaderKey)} title={withShortcutHint(tr('全部展开并查看所有卡片'), restoreCombo, leaderKey)}
        onClick={() => { walk.restoreAll(); terminals?.restoreAll() }}><Icon name="expand" /><span>{tr('全部展开')}</span></button>}
    </nav>
  )
}
