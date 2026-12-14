import {tr} from './i18n.ts'
import {useEffect, useRef, useState, type MouseEvent} from 'react'
import {createPortal} from 'react-dom'
import {HerdrScreen} from './HerdrScreen'
import {machineAccent} from './HerdrHub'
import {Icon} from './Icon'
import type {HerdrTerminal} from './api'
import {useDesk} from './desk'
import type {Rect} from './boardGeometry'
import {useCardDrag} from './WalkLayer'
import type {CanvasTerminalCard} from './useCanvasTerminals'

export function TerminalCanvasCard({card, liveTerm, active, overview, onMove, onActivate, onMinimize, onRemove, onOpenPanel, onMoveToPanel, onOpenHerdr, onReconnect}: {
  card: CanvasTerminalCard
  liveTerm?: HerdrTerminal
  active: boolean
  overview: boolean
  onMove: (rect: Rect) => void
  onActivate: () => void
  onMinimize: () => void
  onRemove: () => void
  onOpenPanel: () => void
  onMoveToPanel: () => void
  onOpenHerdr?: () => void
  onReconnect: () => void
}) {
  const desk = useDesk()
  const cardRef = useRef<HTMLElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const [menu, setMenu] = useState<{x: number; y: number} | null>(null)
  const frame = useCardDrag(cardRef, card, {minW: 360, maxW: 1400, minH: 240, maxH: 1200}, onMove)
  const color = machineAccent(card.machine, !card.machine)
  const status = liveTerm?.status || (card.status === 'ready' ? 'idle' : card.status)
  const title = liveTerm?.title || liveTerm?.name || card.title || card.terminal
  const cwd = liveTerm?.cwd || card.cwd

  useEffect(() => {
    if (!menu) return
    const close = (e: Event) => {
      if (e.type === 'pointerdown' && menuRef.current?.contains(e.target as Node)) return
      setMenu(null)
    }
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setMenu(null) }
    window.addEventListener('pointerdown', close, true)
    window.addEventListener('keydown', onKey)
    window.addEventListener('blur', close)
    window.addEventListener('wheel', close, {passive: true})
    return () => {
      window.removeEventListener('pointerdown', close, true)
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('blur', close)
      window.removeEventListener('wheel', close)
    }
  }, [menu])

  const openContextMenu = (e: MouseEvent) => {
    if (e.shiftKey) return
    e.preventDefault()
    e.stopPropagation()
    if (!active) onActivate()
    const menuW = 204, menuH = onOpenHerdr ? 228 : 196
    const x = Math.max(8, Math.min(e.clientX, window.innerWidth - menuW - 8))
    const y = Math.max(8, Math.min(e.clientY, window.innerHeight - menuH - 8))
    setMenu({x, y})
  }

  const runMenu = (fn: () => void) => {
    setMenu(null)
    fn()
  }

  return (
    <article ref={cardRef} className="walk-card terminal-card" aria-label={tr('终端 {0}', card.terminal)}
      data-active={active} data-overview={overview} hidden={!!card.minimized} style={frame.style}
      onContextMenu={openContextMenu}
      onPointerDownCapture={() => { if (!active) onActivate() }}
      onFocusCapture={() => { if (!active) onActivate() }}>
      <div className="card-handle terminal-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind}>
        <span className="herdr-machine-tag" style={{'--machine-color': color} as React.CSSProperties}>
          {card.machine || tr('本机')}
        </span>
        <i className="herdr-status-dot" data-status={status} title={status} />
        <h2 title={[title, card.terminal, cwd].filter(Boolean).join(' · ')}>{title}</h2>
        <code className="herdr-addr">{card.terminal}</code>
        <button type="button" className="icon-button" title={tr('隐藏终端（收到 Dock，保持后台连接）')} aria-label={tr('隐藏终端')} onClick={onMinimize}>
          <Icon name="minus" />
        </button>
        <button type="button" className="icon-button" title={tr('移到右侧栏打开（关闭画布卡片）')} aria-label={tr('移到右侧栏打开')} onClick={onMoveToPanel}>
          <Icon name="panelRight" />
        </button>
        <button type="button" className="icon-button close-card" title={tr('移出画布（保留后台终端）')} aria-label={tr('移出画布')} onClick={onRemove}>
          <Icon name="close" />
        </button>
      </div>

      {overview ? (
        <div className="terminal-overview" onClick={onActivate}>
          <span className="herdr-machine-tag" style={{'--machine-color': color} as React.CSSProperties}>
            {card.machine || tr('本机')}
          </span>
          <strong>{title}</strong>
          <code>{card.terminal}</code>
          {cwd && <p>{cwd}</p>}
        </div>
      ) : card.status === 'ready' && card.generation ? (
        <HerdrScreen key={card.generation} id={card.id} generation={card.generation} live={liveTerm} autoFocus={active}
          save={(body) => desk.saveAINote({body, provider: `${card.machine || tr('本机')} · ${title}`})} />
      ) : (
        <div className="terminal-placeholder">
          <span>{card.status === 'connecting' ? tr('正在连接 Herdr 终端…') : card.error || tr('终端已断开')}</span>
          {card.status !== 'connecting' && (
            <button type="button" className="plain-button" onClick={onReconnect}>
              <Icon name="refresh" />{tr('重新连接')}
            </button>
          )}
        </div>
      )}

      <div className="card-resize" aria-hidden="true" title={tr('拖动调整大小')} onPointerDown={(e) => frame.down(e, true)} {...frame.bind}>
        <Icon name="resize" />
      </div>

      {menu && createPortal(
        <div ref={menuRef} className="file-menu terminal-context-menu" role="menu" aria-label={tr('终端操作')}
          style={{left: menu.x, top: menu.y}} onContextMenu={(e) => e.preventDefault()}>
          <button type="button" role="menuitem" onClick={() => runMenu(onMoveToPanel)}>
            <Icon name="panelRight" /><span>{tr('移到右侧栏打开')}</span>
          </button>
          <button type="button" role="menuitem" onClick={() => runMenu(onOpenPanel)}>
            <Icon name="expand" /><span>{tr('在右侧栏同时打开')}</span>
          </button>
          {onOpenHerdr && (
            <button type="button" role="menuitem" onClick={() => runMenu(onOpenHerdr)}>
              <Icon name="outgoing" /><span>{tr('在 Herdr 中打开')}</span>
            </button>
          )}
          <hr />
          <button type="button" role="menuitem" onClick={() => runMenu(onMinimize)}>
            <Icon name="minus" /><span>{tr('隐藏终端（收到 Dock）')}</span>
          </button>
          <button type="button" role="menuitem" className="danger" onClick={() => runMenu(onRemove)}>
            <Icon name="close" /><span>{tr('移出画布')}</span>
          </button>
        </div>,
        document.body,
      )}
    </article>
  )
}
