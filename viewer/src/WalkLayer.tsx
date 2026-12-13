import {memo, useCallback, useMemo, useRef, useState, type PointerEvent, type RefObject} from 'react'
import {CardContent, type Connections} from './CardContent'
import {Icon} from './Icon'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {connector, type Rect} from './boardGeometry'
import type {Card, Group, Walk} from './useWalk'
import type {AgentController} from './useAgentCards'

export interface Board {
  walk: Walk; cards: Map<string, GlobalNode>; links: Connections; revision: number
  search: () => void; local: (path: string) => void; create: (point?: {x: number; y: number}) => void
  organize: (path: string) => void; agents?: AgentController; openSettings?: () => void
}

export function readingArea(plot: Element, cardWidth: number) {
  const {clientHeight: height, clientWidth: width} = plot
  const top = width - cardWidth < 144 ? 72 : plot.parentElement?.querySelector('.scope-tools') ? 54 : 20
  let bottom = height - 74
  for (const panel of plot.querySelectorAll<HTMLElement>('.dock-space,.minimap')) {
    if (panel.offsetHeight && panel.offsetLeft <= (width + cardWidth) / 2 + 10) bottom = Math.min(bottom, panel.offsetTop - 14)
  }
  return {height: Math.max(80, bottom - top), bottom}
}

export function useCardDrag(cardRef: RefObject<HTMLElement | null>, rect: Rect, limits: {minW: number; maxW: number; minH: number; maxH: number}, onCommit: (next: Rect) => void, onLive?: (next: Rect | null) => void) {
  const drag = useRef<{x: number; y: number; scale: number; base: Rect; current: Rect; resize: boolean; moved: boolean} | null>(null)
  function down(e: PointerEvent<HTMLDivElement>, resize = false) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button,select,option,input')) return
    e.preventDefault()
    const el = cardRef.current, target = e.currentTarget
    target.setPointerCapture(e.pointerId)
    const scale = (el ? el.getBoundingClientRect().width / el.offsetWidth : target.getBoundingClientRect().width / target.offsetWidth) || 1
    const base = {x: rect.x, y: rect.y, w: rect.w, h: rect.h}
    drag.current = {x: e.clientX, y: e.clientY, scale, base, current: base, resize, moved: false}
  }
  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    const d = drag.current, el = cardRef.current
    if (!d || !el || !e.currentTarget.hasPointerCapture(e.pointerId)) return
    const dx = (e.clientX - d.x) / d.scale, dy = (e.clientY - d.y) / d.scale, b = d.base
    const next: Rect = d.resize
      ? {x: b.x, y: b.y, w: Math.max(limits.minW, Math.min(limits.maxW, b.w + dx)), h: Math.max(limits.minH, Math.min(limits.maxH, b.h + dy))}
      : {x: b.x + dx, y: b.y + dy, w: b.w, h: b.h}
    d.current = next; d.moved = true
    el.style.transform = `translate3d(${next.x}px,${next.y}px,0)`
    if (d.resize) { el.style.width = next.w + 'px'; el.style.height = next.h + 'px' }
    onLive?.(next)
  }
  function finish() {
    const d = drag.current
    if (!d) return
    drag.current = null; onLive?.(null)
    if (d.moved) onCommit(d.current)
  }
  const r = drag.current?.current ?? rect
  return {down, bind: {onPointerMove, onPointerUp: finish, onLostPointerCapture: finish}, style: {width: r.w, height: r.h, transform: `translate3d(${r.x}px,${r.y}px,0)`}}
}

const Content = memo(CardContent)

export function CardPin({walk, card, title}: {walk: Walk; card: Card; title: string}) {
  const label = card.pinned ? '取消固定' : '固定'
  return <button className="icon-button card-pin" aria-label={label + ' ' + title} aria-pressed={!!card.pinned} title={card.pinned ? label : '固定笔记，批量关闭时保留'} onClick={() => walk.togglePin(card.path)}><Icon name="pin" /></button>
}

function Sheet({board, card, active, onLive}: {board: Board; card: Card; active: boolean; onLive: (id: string, rect: Rect | null) => void}) {
  const {walk, links, revision, cards} = board, {path} = card, note = cards.get(path)
  const sheetRef = useRef<HTMLElement>(null), selection = useRef('')
  const open = useCallback((to: string) => walk.open(to, path), [walk.open, path])
  const frame = useCardDrag(sheetRef, card, {minW: 276, maxW: 1440, minH: 224, maxH: 1600}, (next) => walk.change(path, next), (next) => onLive('note:' + path, next))

  const toggleSize = (el: HTMLElement) => {
    const vp = el.closest('.global-plot')!, width = Math.min(1120, Math.max(282, vp.clientWidth - 48))
    walk.toggleSize(path, width, Math.max(224, readingArea(vp, width).height))
  }
  const [visited, setVisited] = useState(!card.minimized)
  if (!visited) { if (card.minimized) return null; setVisited(true) }
  const sizeLabel = card.originalSize ? '还原大小' : '展开阅读'
  const selectCard = (target: EventTarget | null) => {
    if (!active && !(target as Element)?.closest('.card-handle button')) walk.activate(path)
  }

  return (
    <article ref={sheetRef} className="walk-card" aria-label={note?.title || path} data-active={active} data-expanded={!!card.originalSize} hidden={!!card.minimized}
      style={frame.style} onPointerDownCapture={(e) => selectCard(e.target)} onFocusCapture={(e) => selectCard(e.target)}>
      <button className="open-sheet" aria-label="放大阅读" onClick={() => walk.open(path)} />
      <div className="card-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind} onDoubleClick={(e) => { if (!(e.target as Element).closest('button')) toggleSize(e.currentTarget) }}>
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        {board.agents && note && (
          <button className="icon-button card-ai-btn" aria-label="在 AI 面板中提问" title="在 AI 面板中提问，可先选中正文"
            aria-pressed={board.agents.panelOpen && board.agents.cards.some((c) => c.id === board.agents!.activeId && c.sourcePath === path)}
            onPointerDown={() => {
              const sel = window.getSelection(), body = sheetRef.current?.querySelector('.card-content')
              selection.current = sel?.rangeCount && body?.contains(sel.getRangeAt(0).commonAncestorContainer) ? sel.toString().trim() : ''
            }}
            onClick={() => {
              if (!active) walk.activate(path)
              board.agents?.askAboutNote(path, selection.current)
              selection.current = ''
            }}><Icon name="sparkles" /></button>
        )}
        <CardPin walk={walk} card={card} title={note?.title || path} />
        <button className="icon-button" aria-label="移到工作组" title="移动或复制到工作组" onClick={() => board.organize(path)}><Icon name="groups" /></button>
        <button className="icon-button" disabled={!note} aria-label="查看局部关系" title="收起卡片，查看这篇笔记的局部关系" onClick={() => board.local(path)}><Icon name="network" /></button>
        <button className="icon-button" aria-label="最小化到 Dock" title="最小化到 Dock" onClick={() => walk.minimize(path)}><Icon name="minus" /></button>
        <button className="icon-button" aria-label={sizeLabel} title={sizeLabel + ' · 双击标题栏'} onClick={(e) => toggleSize(e.currentTarget)}><Icon name={card.originalSize ? 'shrink' : 'expand'} /></button>
        <button className="icon-button close-card" aria-label="关闭卡片" title="关闭卡片" onClick={() => walk.close(path)}><Icon name="close" /></button>
      </div>
      {note ? <Content note={note} cards={cards} links={links} revision={revision} active={active} open={open} />
        : <div className="missing-card"><p>当前索引中找不到这篇笔记。</p><button className="text-button" onClick={board.search}>搜索笔记</button></div>}
      <div className="card-resize" aria-hidden="true" title="拖动调整大小" onPointerDown={(e) => frame.down(e, true)} {...frame.bind}><Icon name="resize" /></div>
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

export function WalkLayer({board, plane}: {board: Board; plane: RefObject<HTMLDivElement | null>}) {
  const {groups, visible, hops, active} = board.walk
  const byPath = useMemo(() => new Map(visible.map((c) => [c.path, c])), [visible])
  const liveRects = useRef(new Map<string, Rect>()), wireEls = useRef(new Map<string, {el: SVGPathElement; aKey: string; bKey: string}>()), baseRects = useRef(new Map<string, Rect>())
  baseRects.current.clear()
  for (const c of visible) baseRects.current.set('note:' + c.path, c)
  const onLive = useCallback((key: string, rect: Rect | null) => {
    if (rect) liveRects.current.set(key, rect); else liveRects.current.delete(key)
    for (const w of wireEls.current.values()) {
      if (w.aKey !== key && w.bKey !== key) continue
      const a = liveRects.current.get(w.aKey) || baseRects.current.get(w.aKey), b = liveRects.current.get(w.bKey) || baseRects.current.get(w.bKey)
      if (a && b) w.el.setAttribute('d', connector(a, b))
    }
  }, [])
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
          return a && b ? <path ref={bindWire(k, 'note:' + from, 'note:' + to)} className="walk-edge" data-active={active === to || active === from} key={k} d={connector(a, b)} markerStart={both ? 'url(#walk-arrow)' : 'url(#walk-pin)'} markerEnd="url(#walk-arrow)" /> : null
        })}
      </svg>
      {groups.map((group) => <GroupSheets key={group.id} board={board} group={group} onLive={onLive} />)}
    </div>
  )
}

export function WalkBar({board, showSearch}: {board: Board; showSearch: boolean}) {
  const {walk, search} = board, {visible, history, index} = walk
  return (
    <>
      {showSearch && <button className="icon-button" onClick={search} title="搜索笔记" aria-label="搜索笔记"><Icon name="search" /></button>}
      {history.length > 1 && (
        <div className="walk-history" role="group" aria-label="访问历史">
          <button className="icon-button" aria-label="上一个访问的笔记" title="后退  ⌥ ←" disabled={index <= 0} onClick={() => walk.step(-1)}><Icon name="left" /></button>
          <button className="icon-button" aria-label="下一个访问的笔记" title="前进  ⌥ →" disabled={index >= history.length - 1} onClick={() => walk.step(1)}><Icon name="right" /></button>
        </div>
      )}
      {visible.length > 0 && <button className="dock-all" title={'将 ' + visible.length + ' 篇笔记收进 Dock'} aria-label="全部收起到 Dock" onClick={walk.minimizeAll}><Icon name="dock" /><span>全部收起</span></button>}
    </>
  )
}

export function WalkDock({board}: {board: Board}) {
  const {walk, cards} = board, collapsed = walk.group.dockCollapsed, count = walk.docked.length, label = collapsed ? '展开 Dock' : '折叠 Dock'
  return (
    <div className="dock-space">
      <nav className="walk-dock" aria-label={'Dock，已收起 ' + count + ' 篇笔记'}>
        <button className="dock-toggle" title={label} aria-label={label} aria-expanded={!collapsed} onClick={() => walk.setDockCollapsed(!collapsed)}><Icon name="layers" /><span>{count}</span><Icon name="down" /></button>
        <div className="dock-items" hidden={collapsed} onWheel={(e) => { if (!e.deltaX && !e.ctrlKey && !e.metaKey) e.currentTarget.scrollLeft += e.deltaY }}>
          {walk.docked.map(({path, pinned}) => {
            const note = cards.get(path), title = note?.title || path
            return (
              <div className="dock-item" key={path}>
                <button className="dock-note" title={(pinned ? '已固定 · ' : '') + '展开 · ' + path} aria-label={'展开 ' + title} onClick={() => walk.open(path)}>
                  <i style={{color: note ? nodeColor(note) : 'var(--muted)'}}><Icon name={pinned ? 'pin' : 'file'} /></i><span>{title}</span>
                </button>
                <button className="dock-close" title="关闭卡片" aria-label={'关闭 ' + title} onClick={() => walk.close(path)}><Icon name="close" /></button>
              </div>
            )
          })}
        </div>
        {!collapsed && count > 1 && <button className="dock-restore" aria-label="全部展开" title="全部展开并查看所有卡片" onClick={walk.restoreAll}><Icon name="expand" /><span>全部展开</span></button>}
      </nav>
    </div>
  )
}
