import {memo, useMemo, useRef, type PointerEvent, type RefObject} from 'react'
import {CardContent} from './CardContent'
import {Icon} from './Icon'
import type {Connections} from './Inspector'
import {nodeColor, nodeTypeLabel, type GlobalNode} from './globalTypes'
import {connector} from './boardGeometry'
import type {Card, Walk} from './useWalk'
import './walk.css'

export interface Board {
  walk: Walk
  cards: Map<string, GlobalNode>
  links: Connections
  revision: number
  search: () => void
  local: (path: string) => void
}

const Content = memo(CardContent)

function Sheet({board, card, active}: {board: Board; card: Card; active: boolean}) {
  const {walk, links, revision, cards} = board
  const {path, x, y, w, h} = card
  const note = cards.get(path)
  const drag = useRef<{x: number; y: number; scale: number; card: Card; resize: boolean} | null>(null)
  const open = useRef((to: string) => walk.open(to, path)).current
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
      className="walk-card"
      aria-label={note?.title || path}
      data-active={active}
      style={{width: w, height: h, transform: 'translate(' + x + 'px,' + y + 'px)'}}
      onPointerDownCapture={(e) => {
        if (!active && !(e.target as Element).closest('.close-card')) walk.activate(path)
      }}
      onFocusCapture={(e) => {
        if (!active && !(e.target as Element).closest('.close-card')) walk.activate(path)
      }}
    >
      <button className="open-sheet" aria-label="放大阅读" onClick={() => walk.open(path)} />
      <div
        className="card-handle"
        onPointerDown={(e) => down(e)}
        {...handle}
        onDoubleClick={(e) => {
          if (!(e.target as Element).closest('button')) walk.open(path)
        }}
      >
        <i className="note-dot" style={{background: note ? nodeColor(note) : 'var(--muted)'}} />
        <h2 title={(note?.node_type ? nodeTypeLabel(note.node_type) + ' · ' : '') + path}>{note?.title || path}</h2>
        <button
          className="icon-button"
          disabled={!note}
          aria-label="查看局部图谱"
          title="查看局部图谱"
          onClick={() => board.local(path)}
        >
          <Icon name="network" />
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

export function WalkLayer({board, plane}: {board: Board; plane: RefObject<HTMLDivElement | null>}) {
  const {items, hops, active} = board.walk
  const byPath = new Map(items.map((c) => [c.path, c]))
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
        {wires.map(({from, to, both}) => (
          <path
            className="walk-edge"
            data-active={active === to || active === from}
            key={JSON.stringify([from, to])}
            d={connector(byPath.get(from)!, byPath.get(to)!)}
            markerStart={both ? 'url(#walk-arrow)' : 'url(#walk-pin)'}
            markerEnd="url(#walk-arrow)"
          />
        ))}
      </svg>
      {items.map((c) => (
        <Sheet board={board} key={c.path} card={c} active={active === c.path} />
      ))}
    </div>
  )
}

export function WalkBar({board}: {board: Board}) {
  const {walk, cards, search} = board
  const {items, history, index, active} = walk
  const picker = useRef<HTMLDetailsElement>(null)
  return (
    <div className="walk-bar">
      {!!items.length && (
        <>
          <div className="walk-nav">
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
            <i />
            <details
              ref={picker}
              onBlur={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget)) e.currentTarget.open = false
              }}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault()
                  e.currentTarget.open = false
                }
              }}
            >
              <summary title="定位已打开的笔记">
                <Icon name="layers" />
                {items.length} 篇<Icon name="down" />
              </summary>
              <div className="walk-picker popover">
                {items.map((c) => {
                  const n = cards.get(c.path)
                  return (
                    <button
                      key={c.path}
                      title={c.path}
                      aria-current={active === c.path}
                      onClick={() => {
                        picker.current!.open = false
                        walk.open(c.path)
                      }}
                    >
                      <i className="note-dot" style={{background: n ? nodeColor(n) : 'var(--muted)'}} />
                      <span>{n?.title || c.path}</span>
                      {active === c.path && <Icon name="check" />}
                    </button>
                  )
                })}
              </div>
            </details>
          </div>
        </>
      )}
      <button className="add-note" onClick={search} title="搜索笔记并添加到画布">
        <Icon name="plus" />
        添加笔记
      </button>
    </div>
  )
}
