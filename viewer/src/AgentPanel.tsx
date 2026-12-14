import {groupLabel} from './groupState'
import {tr} from './i18n.ts'
import {useEffect, useRef, useState} from 'react'
import {AgentCard, providerDisplayName} from './AgentCard'
import {HerdrHub} from './HerdrHub'
import {Icon} from './Icon'
import type {Board} from './WalkLayer'
import type {AgentController} from './useAgentCards'

export function AgentPanel({board, controller}: {board: Board; controller: AgentController}) {
  const {cards, activeId, panelOpen, hubOpen, activate, openHub, hide, herdr} = controller
  const panel = useRef<HTMLElement>(null), tabs = useRef<HTMLElement>(null)
  const [width, setWidth] = useState<number>(), [expanded, setExpanded] = useState(false)
  const drag = useRef<{origin: number; width: number} | null>(null)
  const resize = (value: number) => setWidth(Math.max(320, Math.min(value, (panel.current?.parentElement?.clientWidth || 800) - 320)))
  useEffect(() => {
    if (panelOpen) tabs.current?.querySelector('[aria-current=true]')?.scrollIntoView({inline: 'nearest', block: 'nearest'})
    else setExpanded(false)
  }, [activeId, panelOpen, hubOpen])
  if (!cards.length && !hubOpen) return null

  function openNote(path: string) {
    if (panel.current && panel.current.offsetWidth >= (panel.current.parentElement?.clientWidth || Infinity) - 1) {
      if (expanded) setExpanded(false)
      else hide()
    }
    board.walk.open(path)
  }
  const termCount = herdr?.terminals?.length || 0
  return (
    <aside className="agent-panel" id="agent-panel" aria-label={tr('AI 助手与终端面板')} ref={panel} hidden={!panelOpen}
      data-expanded={expanded} style={{width}} onKeyDown={(e) => {
        if (e.key === 'Escape' && !e.nativeEvent.isComposing && !e.defaultPrevented) {
          e.preventDefault()
          if (expanded) setExpanded(false)
          else { hide(); document.querySelector<HTMLButtonElement>('.herdr-launch')?.focus() }
        }
      }}>
      <div className="panel-resize" role="separator" aria-label={tr('调整 AI 面板宽度')} aria-orientation="vertical" tabIndex={0}
        title={tr('拖动调整宽度，双击恢复')} onDoubleClick={() => setWidth(undefined)}
        onKeyDown={(e) => {
          if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
          e.preventDefault(); resize(panel.current!.offsetWidth + (e.key === 'ArrowLeft' ? 24 : -24))
        }}
        onPointerDown={(e) => {
          if (e.button !== 0) return
          e.currentTarget.setPointerCapture(e.pointerId)
          drag.current = {origin: e.clientX, width: panel.current!.offsetWidth}
        }}
        onPointerMove={(e) => { const d = drag.current; if (d && e.currentTarget.hasPointerCapture(e.pointerId)) resize(d.width + d.origin - e.clientX) }}
        onLostPointerCapture={() => { drag.current = null }} />
      <header className="agent-panel-header">
        <nav aria-label={tr('终端会话')} ref={tabs} onWheel={(e) => { if (!e.deltaX) e.currentTarget.scrollLeft += e.deltaY }}>
          <div className="agent-tab herdr-hub-tab" data-current={hubOpen}>
            <button type="button" aria-current={hubOpen} title={tr('当前工作区终端列表')} onClick={() => openHub()}>
              <Icon name="terminal" /><span>{tr('终端列表{0}', termCount ? ` (${termCount})` : '')}</span>
            </button>
          </div>
          {cards.map((c) => {
            const title = (c.sourcePath && (board.cards.get(c.sourcePath)?.title || c.sourcePath)) ||
              (c.terminal && (c.agentName || c.terminal)) || c.messages[0]?.text.split('\n')[0] || tr('终端')
            const pending = c.permissions.length > 0 || c.status === 'blocked'
            const isCurrent = !hubOpen && c.id === activeId
            return <div className="agent-tab" key={c.tabId} data-current={isCurrent}>
              <button type="button" aria-current={isCurrent} title={providerDisplayName(c.provider, controller.providers) + ' · ' + title}
                onClick={() => activate(c.id)}>
                <Icon name="terminal" /><span>{title}</span>
                {(pending || c.turnId) && <i data-pending={pending} aria-label={pending ? tr('等待确认') : tr('运行中')} />}
              </button>
              <button type="button" className="icon-button" title={c.terminal ? tr('断开连接，保留 Herdr 终端') : tr('关闭会话')} aria-label={tr('关闭会话 {0}', title)}
                onClick={() => controller.close(c.id)}><Icon name="close" /></button>
            </div>
          })}
        </nav>
        <button className="icon-button panel-expand" title={expanded ? tr('恢复侧栏') : tr('展开面板')} aria-label={expanded ? tr('恢复侧栏') : tr('展开面板')} onClick={() => setExpanded(!expanded)}><Icon name={expanded ? 'shrink' : 'expand'} /></button>
        <button className="icon-button" title={tr('收起终端面板')} aria-label={tr('收起终端面板')} onClick={hide}><Icon name="panelRight" /></button>
      </header>
      {hubOpen && panelOpen && board.terminals && (
        <HerdrHub controller={controller} canvasTerminals={board.terminals} vaultRoot={board.walk.root} groupName={groupLabel(board.walk.group)} openSettings={board.openSettings ? () => board.openSettings?.('machines') : undefined} />
      )}
      {cards.map((card) => <AgentCard key={card.tabId} card={card} active={panelOpen && !hubOpen && card.id === activeId} vaultRoot={board.walk.root}
        controller={controller} cards={board.cards} activeNote={board.walk.active} openNotes={board.walk.visible.map((c) => c.path)}
        openNote={openNote} openSettings={() => board.openSettings?.('agent')} />)}
    </aside>
  )
}
