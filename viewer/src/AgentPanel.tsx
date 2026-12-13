import {useEffect, useRef, useState} from 'react'
import {AgentCard, providerDisplayName} from './AgentCard'
import {Icon} from './Icon'
import type {Board} from './WalkLayer'
import type {AgentController} from './useAgentCards'

export function AgentPanel({board, controller}: {board: Board; controller: AgentController}) {
  const {cards, activeId, panelOpen, activate, togglePanel, hide} = controller
  const panel = useRef<HTMLElement>(null), tabs = useRef<HTMLElement>(null)
  const [width, setWidth] = useState<number>(), [expanded, setExpanded] = useState(false)
  const drag = useRef<{origin: number; width: number} | null>(null)
  const resize = (value: number) => setWidth(Math.max(320, Math.min(value, (panel.current?.parentElement?.clientWidth || 800) - 320)))
  useEffect(() => {
    if (panelOpen) tabs.current?.querySelector('[aria-current=true]')?.scrollIntoView({inline: 'nearest', block: 'nearest'})
    else setExpanded(false)
  }, [activeId, panelOpen])
  if (!cards.length) return null

  function openNote(path: string) {
    if (panel.current && panel.current.offsetWidth >= (panel.current.parentElement?.clientWidth || Infinity) - 1) {
      if (expanded) setExpanded(false)
      else hide()
    }
    board.walk.open(path)
  }
  return (
    <aside className="agent-panel" id="agent-panel" aria-label="AI 助手面板" ref={panel} hidden={!panelOpen}
      data-expanded={expanded} style={{width}} onKeyDown={(e) => {
        if (e.key === 'Escape' && !e.nativeEvent.isComposing && !e.defaultPrevented) {
          e.preventDefault()
          if (expanded) setExpanded(false)
          else { hide(); document.querySelector<HTMLButtonElement>('.agent-launch')?.focus() }
        }
      }}>
      <div className="panel-resize" role="separator" aria-label="调整 AI 面板宽度" aria-orientation="vertical" tabIndex={0}
        title="拖动调整宽度，双击恢复" onDoubleClick={() => setWidth(undefined)}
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
        <nav aria-label="AI 会话" ref={tabs} onWheel={(e) => { if (!e.deltaX) e.currentTarget.scrollLeft += e.deltaY }}>
          {cards.map((c) => {
            const title = (c.sourcePath && (board.cards.get(c.sourcePath)?.title || c.sourcePath)) ||
              (c.terminal && (c.agentName || c.terminal)) || c.messages[0]?.text.split('\n')[0] || '新会话'
            const pending = c.permissions.length > 0 || c.status === 'blocked'
            return <div className="agent-tab" key={c.tabId} data-current={c.id === activeId}>
              <button type="button" aria-current={c.id === activeId} title={providerDisplayName(c.provider, controller.providers) + ' · ' + title}
                onClick={() => activate(c.id)}>
                <Icon name={c.runtime === 'herdr' ? 'terminal' : 'sparkles'} /><span>{title}</span>
                {(pending || c.turnId) && <i data-pending={pending} aria-label={pending ? '等待确认' : '生成中'} />}
              </button>
              <button type="button" className="icon-button" title={c.terminal ? '断开连接，保留 Herdr 终端' : '关闭会话'} aria-label={'关闭会话 ' + title}
                onClick={() => controller.close(c.id)}><Icon name="close" /></button>
            </div>
          })}
        </nav>
        <button className="icon-button" title="新建会话" aria-label="新建 AI 会话" onClick={() => togglePanel(true)}><Icon name="plus" /></button>
        <button className="icon-button" title="AI 设置" aria-label="AI 设置" onClick={board.openSettings}><Icon name="settings" /></button>
        <button className="icon-button panel-expand" title={expanded ? '恢复侧栏' : '展开面板'} aria-label={expanded ? '恢复侧栏' : '展开面板'} onClick={() => setExpanded(!expanded)}><Icon name={expanded ? 'shrink' : 'expand'} /></button>
        <button className="icon-button" title="收起面板，保留会话" aria-label="收起 AI 面板" onClick={hide}><Icon name="panelRight" /></button>
      </header>
      {cards.map((card) => <AgentCard key={card.tabId} card={card} active={panelOpen && card.id === activeId} vaultRoot={board.walk.root}
        controller={controller} cards={board.cards} activeNote={board.walk.active} openNotes={board.walk.visible.map((c) => c.path)}
        openNote={openNote} openSettings={() => board.openSettings?.()} />)}
    </aside>
  )
}
