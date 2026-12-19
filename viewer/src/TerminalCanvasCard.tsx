import {tr} from './i18n.ts'
import {useRef, useState, type MouseEvent} from 'react'
import {TerminalMenu, type MenuPoint} from './TerminalMenu'
import {HerdrScreen} from './HerdrScreen'
import {machineAccent} from './HerdrHub'
import {Icon} from './Icon'
import type {HerdrTerminal} from './api'
import {useDesk} from './desk'
import type {Rect} from './boardGeometry'
import {useCardDrag} from './WalkLayer'
import type {CanvasTerminalCard} from './useCanvasTerminals'

export function TerminalCanvasCard({card, liveTerm, active, overview, onMove, onActivate, onToggleFullscreen, onMinimize, onRemove, onOpenPanel, onMoveToPanel, onOpenHerdr, onReconnect}: {
  card: CanvasTerminalCard
  liveTerm?: HerdrTerminal
  active: boolean
  overview: boolean
  onMove: (rect: Rect) => void
  onActivate: () => void
  onToggleFullscreen: () => void
  onMinimize: () => void
  onRemove: () => void
  onOpenPanel: () => void
  onMoveToPanel: () => void
  onOpenHerdr?: () => void
  onReconnect: () => void
}) {
  const desk = useDesk()
  const cardRef = useRef<HTMLElement>(null)
  const [menu, setMenu] = useState<MenuPoint | null>(null)
  const frame = useCardDrag(cardRef, card, {minW: 360, maxW: Math.max(3200, Math.ceil(card.w)), minH: 240, maxH: Math.max(3200, Math.ceil(card.h))}, onMove)
  const color = machineAccent(card.machine, !card.machine)
  const status = liveTerm?.status || (card.status === 'ready' ? 'idle' : card.status)
  const title = liveTerm?.title || liveTerm?.name || card.title || card.terminal
  const cwd = liveTerm?.cwd || card.cwd

  const openContextMenu = (e: MouseEvent) => {
    if (e.shiftKey) return
    e.preventDefault()
    e.stopPropagation()
    if (!active) onActivate()
    setMenu({x: e.clientX, y: e.clientY})
  }

  return (
    <article ref={cardRef} className="walk-card terminal-card" data-terminal-id={card.id} aria-label={tr('终端 {0}', card.terminal)}
      data-active={active} data-expanded={!!card.originalRect} data-overview={overview} hidden={!!card.minimized} style={frame.style}
      onContextMenu={openContextMenu}
      onPointerDownCapture={() => { if (!active) onActivate() }}
      onFocusCapture={() => { if (!active) onActivate() }}>
      <div className="card-handle terminal-handle" onPointerDown={(e) => frame.down(e)} {...frame.bind}
        onDoubleClick={(e) => { if (!(e.target as Element).closest('button')) onToggleFullscreen() }}>
        <span className="herdr-machine-tag" style={{'--machine-color': color} as React.CSSProperties}>
          {card.machine || tr('本机')}
        </span>
        <i className="herdr-status-dot" data-status={status} title={status} />
        <h2 title={[title, card.terminal, cwd].filter(Boolean).join(' · ')}>{title}</h2>
        <code className="herdr-addr">{card.terminal}</code>
        <button type="button" className="icon-button" title={tr('隐藏终端（收到 Dock，保持后台连接）')} aria-label={tr('隐藏终端')} onClick={onMinimize}>
          <Icon name="minus" />
        </button>
        <button type="button" className="icon-button"
          title={card.originalRect ? tr('还原大小') + ' (Ctrl+Enter)' : tr('全屏展示') + ' (Ctrl+Enter)'}
          aria-label={card.originalRect ? tr('还原大小') : tr('全屏展示')}
          onClick={onToggleFullscreen}>
          <Icon name={card.originalRect ? 'shrink' : 'expand'} />
        </button>
        <button type="button" className="icon-button" title={tr('移到左侧栏打开（关闭画布卡片）')} aria-label={tr('移到左侧栏打开')} onClick={onMoveToPanel}>
          <Icon name="menu" />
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

      {menu && <TerminalMenu point={menu} dismiss={setMenu} actions={[
        {label: tr('移到左侧栏打开'), icon: 'menu', run: onMoveToPanel},
        {label: tr('在左侧栏同时打开'), icon: 'expand', run: onOpenPanel},
        ...(onOpenHerdr ? [{label: tr('在 Herdr 中打开'), icon: 'outgoing', run: onOpenHerdr}] : []),
        {label: tr('隐藏终端（收到 Dock）'), icon: 'minus', divider: true, run: onMinimize},
        {label: tr('移出画布'), icon: 'close', danger: true, run: onRemove},
      ]} />}
    </article>
  )
}
